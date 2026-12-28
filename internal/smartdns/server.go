package smartdns

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Stats exposes live Smart DNS and SNI Proxy metrics for the panel API/UI.
type Stats struct {
	Enabled       bool          `json:"enabled"`
	Running       bool          `json:"running"`
	SNIRunning    bool          `json:"sniRunning"`
	UDPRunning    bool          `json:"udpRunning"`
	DoTRunning    bool          `json:"dotRunning"`
	ActiveDomains int           `json:"activeDomains"`
	CacheSize     int           `json:"cacheSize"`
	CacheHits     int64         `json:"cacheHits"`
	CacheMisses   int64         `json:"cacheMisses"`
	CacheHitRate  float64       `json:"cacheHitRate"`
	DoHQueries    int64         `json:"dohQueries"`
	UDPQueries    int64         `json:"udpQueries"`
	DoTQueries    int64         `json:"dotQueries"`
	Rewritten     int64         `json:"rewritten"`
	Blocked       int64         `json:"blocked"`
	SNIActive     int64         `json:"sniActive"`
	SNIBytesUp    int64         `json:"sniBytesUp"`
	SNIBytesDown  int64         `json:"sniBytesDown"`
	ActiveClients int           `json:"activeClients"`
	Clients       []ClientEntry `json:"clients"`
}

type cacheEntry struct {
	resp      []byte
	expiresAt time.Time
}

type ipTokenEntry struct {
	token     string
	expiresAt time.Time
}

type rateBucket struct {
	windowStart time.Time
	count       int
}

// DDNSResult summarizes a successful client dynamic IP whitelist update.
type DDNSResult struct {
	OK        bool   `json:"ok"`
	Client    string `json:"client"`
	IP        string `json:"ip"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Manager coordinates Smart DNS DoH handling, TTL cache, allowlist SNI Proxy,
// optional whitelisted UDP/53 listener, and per-client live accounting.
type Manager struct {
	mu           sync.RWMutex
	cfg          Config
	matcher      *Matcher
	whitelist    []*net.IPNet
	sni          *sniProxy
	dot          *dotServer
	udpConn      *net.UDPConn
	udpDone      chan struct{}
	cache        map[string]cacheEntry
	ipTokens     map[string]ipTokenEntry
	rates        map[string]rateBucket
	ddnsRates    map[string]time.Time
	clientsLive  map[string]*ClientEntry
	cacheHits    atomic.Int64
	cacheMisses  atomic.Int64
	dohQueries   atomic.Int64
	udpQueries   atomic.Int64
	dotQueries   atomic.Int64
	rewritten    atomic.Int64
	blockedCount atomic.Int64
	sniBytesUp   atomic.Int64
	sniBytesDown atomic.Int64
}

// DefaultManager is the process-wide Smart DNS manager instance.
var DefaultManager = NewManager()

// NewManager creates an initialized, disabled Manager.
func NewManager() *Manager {
	cfg := DefaultConfig()
	return &Manager{
		cfg:         cfg,
		matcher:     NewMatcher(&cfg),
		cache:       make(map[string]cacheEntry),
		ipTokens:    make(map[string]ipTokenEntry),
		rates:       make(map[string]rateBucket),
		ddnsRates:   make(map[string]time.Time),
		clientsLive: make(map[string]*ClientEntry),
	}
}

func (m *Manager) snapshotConfig() Config {
	m.mu.RLock()
	cfg := m.cfg.Clone()
	m.mu.RUnlock()
	return cfg
}

// Reload applies a new configuration atomically and starts/stops listeners cleanly.
func (m *Manager) Reload(cfg Config) error {
	cfg.Normalize()
	var parsedWL []*net.IPNet
	for _, cidr := range cfg.IPWhitelist {
		if _, ipNet, err := net.ParseCIDR(cidr); err == nil {
			parsedWL = append(parsedWL, ipNet)
		}
	}

	m.mu.Lock()
	oldSNI := m.sni
	oldDoT := m.dot
	oldUDP := m.udpConn
	oldUDPDone := m.udpDone
	m.sni = nil
	m.dot = nil
	m.udpConn = nil
	m.udpDone = nil

	// Preserve live counters for existing client tokens across config reloads.
	nextLive := make(map[string]*ClientEntry, len(cfg.Clients))
	for i := range cfg.Clients {
		cl := cfg.Clients[i]
		if prev, ok := m.clientsLive[cl.Token]; ok {
			cl.Queries = prev.Queries
			cl.BytesUp = prev.BytesUp
			cl.BytesDown = prev.BytesDown
			cl.LastSeen = prev.LastSeen
			cl.LastIP = prev.LastIP
			if cl.DDNSIP == "" && prev.DDNSIP != "" {
				cl.DDNSIP = prev.DDNSIP
				cl.DDNSUpdatedAt = prev.DDNSUpdatedAt
			}
		}
		copyCl := cl
		nextLive[cl.Token] = &copyCl
	}
	m.clientsLive = nextLive
	m.cfg = cfg
	m.whitelist = parsedWL
	m.matcher.Rebuild(&cfg)
	m.mu.Unlock()

	if oldSNI != nil {
		oldSNI.stop()
	}
	if oldDoT != nil {
		oldDoT.stop()
	}
	if oldUDPDone != nil {
		select {
		case <-oldUDPDone:
		default:
			close(oldUDPDone)
		}
	}
	if oldUDP != nil {
		_ = oldUDP.Close()
	}

	if !cfg.Enabled {
		return nil
	}

	var firstErr error
	if cfg.SNIListen != "" {
		p, err := startSNIProxy(m, cfg.SNIListen)
		if err != nil {
			firstErr = err
		} else {
			m.mu.Lock()
			m.sni = p
			m.mu.Unlock()
		}
	}
	if cfg.DoTEnabled {
		ds, err := startDoTServer(m, cfg)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			m.mu.Lock()
			m.dot = ds
			m.mu.Unlock()
		}
	}
	if cfg.UDPEnabled && cfg.UDPListen != "" {
		addr, err := net.ResolveUDPAddr("udp", cfg.UDPListen)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			conn, err := net.ListenUDP("udp", addr)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				done := make(chan struct{})
				m.mu.Lock()
				m.udpConn = conn
				m.udpDone = done
				m.mu.Unlock()
				go m.serveUDP(conn, done)
			}
		}
	}
	return firstErr
}

// Stop gracefully shuts down all Smart DNS listeners.
func (m *Manager) Stop() {
	m.mu.Lock()
	oldSNI := m.sni
	oldDoT := m.dot
	oldUDP := m.udpConn
	oldUDPDone := m.udpDone
	m.sni = nil
	m.dot = nil
	m.udpConn = nil
	m.udpDone = nil
	m.mu.Unlock()

	if oldSNI != nil {
		oldSNI.stop()
	}
	if oldDoT != nil {
		oldDoT.stop()
	}
	if oldUDPDone != nil {
		select {
		case <-oldUDPDone:
		default:
			close(oldUDPDone)
		}
	}
	if oldUDP != nil {
		_ = oldUDP.Close()
	}
}

// TestDomain checks host against the active matcher.
func (m *Manager) TestDomain(host string) MatchResult {
	return m.matcher.TestDomain(host)
}

// Stats returns a thread-safe snapshot of live counters and client accounting.
func (m *Manager) Stats() Stats {
	m.mu.RLock()
	cfg := m.cfg
	sniRunning := m.sni != nil
	udpRunning := m.udpConn != nil
	dotRunning := m.dot != nil
	cacheSize := len(m.cache)
	var sniActive int64
	if m.sni != nil {
		sniActive = m.sni.active.Load()
	}
	clients := make([]ClientEntry, 0, len(m.clientsLive))
	activeClients := 0
	nowMs := time.Now().UnixMilli()
	for _, cl := range cfg.Clients {
		if live, ok := m.clientsLive[cl.Token]; ok {
			clients = append(clients, *live)
			if live.Enabled && (live.ExpiresAt == 0 || live.ExpiresAt > nowMs) {
				activeClients++
			}
		}
	}
	m.mu.RUnlock()

	hits := m.cacheHits.Load()
	misses := m.cacheMisses.Load()
	var hitRate float64
	if total := hits + misses; total > 0 {
		hitRate = float64(hits) * 100 / float64(total)
	}
	return Stats{
		Enabled:       cfg.Enabled,
		Running:       cfg.Enabled && (sniRunning || udpRunning || dotRunning || true),
		SNIRunning:    sniRunning,
		UDPRunning:    udpRunning,
		DoTRunning:    dotRunning,
		ActiveDomains: m.matcher.ActiveCount(),
		CacheSize:     cacheSize,
		CacheHits:     hits,
		CacheMisses:   misses,
		CacheHitRate:  hitRate,
		DoHQueries:    m.dohQueries.Load(),
		UDPQueries:    m.udpQueries.Load(),
		DoTQueries:    m.dotQueries.Load(),
		Rewritten:     m.rewritten.Load(),
		Blocked:       m.blockedCount.Load(),
		SNIActive:     sniActive,
		SNIBytesUp:    m.sniBytesUp.Load(),
		SNIBytesDown:  m.sniBytesDown.Load(),
		ActiveClients: activeClients,
		Clients:       clients,
	}
}

func (m *Manager) allowRate(ip string, rps int) bool {
	if ip == "" || rps <= 0 {
		return true
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.rates[ip]
	if now.Sub(b.windowStart) >= time.Second {
		m.rates[ip] = rateBucket{windowStart: now, count: 1}
		return true
	}
	if b.count >= rps {
		return false
	}
	b.count++
	m.rates[ip] = b
	return true
}

func (m *Manager) isWhitelisted(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	nowMs := time.Now().UnixMilli()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, ipNet := range m.whitelist {
		if ipNet.Contains(ip) {
			return true
		}
	}
	for _, cl := range m.clientsLive {
		if !cl.Enabled || (cl.ExpiresAt > 0 && cl.ExpiresAt <= nowMs) || cl.DDNSIP == "" {
			continue
		}
		if ddnsIP := net.ParseIP(cl.DDNSIP); ddnsIP != nil && ddnsIP.Equal(ip) {
			return true
		}
	}
	return false
}

// ClientByToken returns a snapshot copy of the live client entry if it exists.
func (m *Manager) ClientByToken(token string) (ClientEntry, bool) {
	token = strings.TrimSpace(token)
	m.mu.RLock()
	defer m.mu.RUnlock()
	cl, ok := m.clientsLive[token]
	if !ok {
		return ClientEntry{}, false
	}
	return *cl, true
}

// UpdateClientDDNS validates token and IP, enforces a per-token cooldown, and
// updates the client's dynamic IPv4/IPv6 whitelist entry for UDP/53 & DoT fallback.
func (m *Manager) UpdateClientDDNS(token, rawIP, remoteIP string) (DDNSResult, int, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return DDNSResult{}, http.StatusForbidden, errors.New("unauthorized")
	}

	targetRaw := strings.TrimSpace(rawIP)
	if targetRaw == "" {
		targetRaw = strings.TrimSpace(remoteIP)
	}
	addr, err := netip.ParseAddr(targetRaw)
	if err != nil {
		return DDNSResult{}, http.StatusBadRequest, errors.New("invalid IP address")
	}
	addr = addr.Unmap()
	ipStr := addr.String()

	now := time.Now()
	nowMs := now.UnixMilli()

	m.mu.Lock()
	defer m.mu.Unlock()
	cl, ok := m.clientsLive[token]
	if !ok || !cl.Enabled {
		return DDNSResult{}, http.StatusForbidden, errors.New("unauthorized")
	}
	if cl.ExpiresAt > 0 && cl.ExpiresAt <= nowMs {
		return DDNSResult{}, http.StatusForbidden, errors.New("token expired")
	}
	if last, exists := m.ddnsRates[token]; exists && now.Sub(last) < 10*time.Second {
		return DDNSResult{}, http.StatusTooManyRequests, errors.New("rate limit exceeded")
	}
	m.ddnsRates[token] = now
	cl.DDNSIP = ipStr
	cl.DDNSUpdatedAt = nowMs
	cl.LastIP = ipStr
	cl.LastSeen = nowMs
	for i := range m.cfg.Clients {
		if m.cfg.Clients[i].Token == token {
			m.cfg.Clients[i].DDNSIP = ipStr
			m.cfg.Clients[i].DDNSUpdatedAt = nowMs
			break
		}
	}
	return DDNSResult{
		OK:        true,
		Client:    cl.Name,
		IP:        ipStr,
		UpdatedAt: nowMs,
	}, http.StatusOK, nil
}

func (m *Manager) authorizeToken(token string, clientIP string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	nowMs := time.Now().UnixMilli()
	m.mu.Lock()
	defer m.mu.Unlock()
	cl, ok := m.clientsLive[token]
	if !ok || !cl.Enabled {
		return false
	}
	if cl.ExpiresAt > 0 && cl.ExpiresAt <= nowMs {
		return false
	}
	cl.Queries++
	cl.LastSeen = nowMs
	cl.LastIP = clientIP
	if clientIP != "" {
		m.ipTokens[clientIP] = ipTokenEntry{
			token:     token,
			expiresAt: time.Now().Add(10 * time.Minute),
		}
	}
	return true
}

func (m *Manager) recordBytes(clientIP string, up int64, down int64) {
	if up > 0 {
		m.sniBytesUp.Add(up)
	}
	if down > 0 {
		m.sniBytesDown.Add(down)
	}
	if clientIP == "" {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.ipTokens[clientIP]
	if !ok || now.After(entry.expiresAt) {
		return
	}
	if cl, exists := m.clientsLive[entry.token]; exists {
		cl.BytesUp += up
		cl.BytesDown += down
		cl.LastSeen = now.UnixMilli()
	}
}

func (m *Manager) getCache(key string) ([]byte, bool) {
	now := time.Now()
	m.mu.RLock()
	entry, ok := m.cache[key]
	m.mu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		m.cacheMisses.Add(1)
		return nil, false
	}
	m.cacheHits.Add(1)
	out := make([]byte, len(entry.resp))
	copy(out, entry.resp)
	return out, true
}

func (m *Manager) setCache(key string, resp []byte, ttl time.Duration, maxEntries int) {
	if maxEntries <= 0 || len(resp) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.cache) >= maxEntries {
		now := time.Now()
		for k, v := range m.cache {
			if now.After(v.expiresAt) {
				delete(m.cache, k)
			}
		}
		if len(m.cache) >= maxEntries {
			for k := range m.cache {
				delete(m.cache, k)
				break
			}
		}
	}
	cp := make([]byte, len(resp))
	copy(cp, resp)
	m.cache[key] = cacheEntry{
		resp:      cp,
		expiresAt: time.Now().Add(ttl),
	}
}

// resolveDNS handles one RFC 1035 wire query (rewrite if matched, otherwise cache + upstream).
func (m *Manager) resolveDNS(query []byte) []byte {
	hdr, q, err := ParseFirstQuestion(query)
	if err != nil {
		return BuildRCodeResponse(query, RCodeFormErr)
	}
	cfg := m.snapshotConfig()
	match := m.matcher.TestDomain(q.Name)
	if match.Matched && q.QClass == ClassIN {
		if q.QType == TypeA && cfg.EdgeIPv4 != "" {
			if resp, rErr := BuildAddressResponse(query, q, net.ParseIP(cfg.EdgeIPv4), uint32(cfg.ResponseTTLSec)); rErr == nil {
				m.rewritten.Add(1)
				return resp
			}
		} else if q.QType == TypeAAAA {
			if cfg.EdgeIPv6 != "" {
				if resp, rErr := BuildAddressResponse(query, q, net.ParseIP(cfg.EdgeIPv6), uint32(cfg.ResponseTTLSec)); rErr == nil {
					m.rewritten.Add(1)
					return resp
				}
			} else if cfg.EdgeIPv4 != "" {
				// Return clean NODATA so clients immediately fall back to Edge IPv4.
				if resp, rErr := BuildEmptyNoError(query, q); rErr == nil {
					m.rewritten.Add(1)
					return resp
				}
			}
		}
	}

	cacheKey := fmt.Sprintf("%s:%d:%d", q.Name, q.QType, q.QClass)
	if cached, ok := m.getCache(cacheKey); ok {
		if len(cached) >= 2 && len(query) >= 2 {
			cached[0] = byte(hdr.ID >> 8)
			cached[1] = byte(hdr.ID & 0xFF)
		}
		return cached
	}

	resp, err := forwardUpstream(query, cfg.UpstreamDNS)
	if err != nil {
		return BuildRCodeResponse(query, RCodeServFail)
	}
	ttl := ExtractMinTTL(resp, time.Duration(cfg.CacheTTLSec)*time.Second)
	m.setCache(cacheKey, resp, ttl, cfg.CacheMaxEntries)
	return resp
}

func forwardUpstream(query []byte, upstream string) ([]byte, error) {
	conn, err := net.DialTimeout("udp", upstream, 3*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (m *Manager) serveUDP(conn *net.UDPConn, done chan struct{}) {
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-done:
				return
			default:
				continue
			}
		}
		ip := addr.IP.String()
		cfg := m.snapshotConfig()
		if !m.isWhitelisted(ip) || !m.allowRate(ip, cfg.RateLimitRPS) {
			m.blockedCount.Add(1)
			continue
		}
		m.udpQueries.Add(1)
		query := make([]byte, n)
		copy(query, buf[:n])
		go func(q []byte, dst *net.UDPAddr) {
			resp := m.resolveDNS(q)
			_, _ = conn.WriteToUDP(resp, dst)
		}(query, addr)
	}
}

// HandleDoH serves RFC 8484 DNS-over-HTTPS requests at /dns-query/:token.
func (m *Manager) HandleDoH(w http.ResponseWriter, r *http.Request, token string) {
	cfg := m.snapshotConfig()
	if !cfg.Enabled {
		http.Error(w, "smart dns disabled", http.StatusServiceUnavailable)
		return
	}
	clientIP := r.RemoteAddr
	if host, _, err := net.SplitHostPort(clientIP); err == nil {
		clientIP = host
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		clientIP = strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if !m.allowRate(clientIP, cfg.RateLimitRPS) {
		m.blockedCount.Add(1)
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	if !m.authorizeToken(token, clientIP) {
		m.blockedCount.Add(1)
		http.Error(w, "unauthorized", http.StatusForbidden)
		return
	}

	var query []byte
	var err error
	switch r.Method {
	case http.MethodGet:
		b64 := r.URL.Query().Get("dns")
		if b64 == "" {
			http.Error(w, "missing dns query parameter", http.StatusBadRequest)
			return
		}
		query, err = base64.RawURLEncoding.DecodeString(b64)
		if err != nil {
			query, err = base64.URLEncoding.DecodeString(b64)
		}
	case http.MethodPost:
		query, err = io.ReadAll(io.LimitReader(r.Body, 4096))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err != nil || len(query) < 12 {
		http.Error(w, "invalid dns message", http.StatusBadRequest)
		return
	}

	m.dohQueries.Add(1)
	resp := m.resolveDNS(query)
	w.Header().Set("Content-Type", "application/dns-message")
	w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d", cfg.ResponseTTLSec))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp)
}

func isDisallowedExternalIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

var allowedExternalListHosts = map[string]string{
	"raw.githubusercontent.com":  "raw.githubusercontent.com",
	"gist.githubusercontent.com": "gist.githubusercontent.com",
	"github.com":                 "github.com",
	"cdn.jsdelivr.net":           "cdn.jsdelivr.net",
	"gitlab.com":                 "gitlab.com",
	"bitbucket.org":              "bitbucket.org",
}

func validateExternalURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, errors.New("external list URL must use https with a valid public host")
	}
	if u.User != nil {
		return nil, errors.New("external list URL must not contain credentials")
	}
	safeHost, ok := allowedExternalListHosts[strings.ToLower(u.Hostname())]
	if !ok {
		return nil, errors.New("external list host is not in the allowlist (use GitHub, GitLab, jsDelivr, Bitbucket, or upload the file directly)")
	}
	return &url.URL{
		Scheme:   "https",
		Host:     safeHost,
		Path:     u.Path,
		RawQuery: u.RawQuery,
	}, nil
}

// FetchExternalList downloads and parses a remote domain list with strict SSRF
// protections (HTTPS-only, public-IP dial validation, redirect checks, 2MB cap).
func FetchExternalList(ctx context.Context, rawURL string) ([]string, error) {
	u, err := validateExternalURL(rawURL)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(dCtx context.Context, network, addr string) (net.Conn, error) {
			host, port, splitErr := net.SplitHostPort(addr)
			if splitErr != nil {
				return nil, splitErr
			}
			ips, lookupErr := net.DefaultResolver.LookupIPAddr(dCtx, host)
			if lookupErr != nil || len(ips) == 0 {
				return nil, errors.New("failed to resolve external list host")
			}
			for _, ipAddr := range ips {
				if isDisallowedExternalIP(ipAddr.IP) {
					return nil, errors.New("external list resolved to a disallowed private or local IP")
				}
			}
			return dialer.DialContext(dCtx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if _, vErr := validateExternalURL(req.URL.String()); vErr != nil {
				return vErr
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("external list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	return ParseDomainList(string(body)), nil
}
