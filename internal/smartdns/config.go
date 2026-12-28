package smartdns

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"strings"
)

// ClientEntry represents one authorized DoH client token and its live stats.
type ClientEntry struct {
	Token         string `json:"token"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	ExpiresAt     int64  `json:"expiresAt"` // Unix ms; 0 = never expires
	Queries       int64  `json:"queries"`
	BytesUp       int64  `json:"bytesUp"`
	BytesDown     int64  `json:"bytesDown"`
	LastSeen      int64  `json:"lastSeen"` // Unix ms
	LastIP        string `json:"lastIp"`
	DDNSIP        string `json:"ddnsIp,omitempty"`
	DDNSUpdatedAt int64  `json:"ddnsUpdatedAt,omitempty"` // Unix ms
}

// Config holds the full persistent Smart DNS + Allowlist SNI Proxy configuration.
// Disabled by default so existing servers keep unchanged behavior until opted in.
type Config struct {
	Enabled           bool          `json:"enabled"`
	EdgeIPv4          string        `json:"edgeIPv4"`
	EdgeIPv6          string        `json:"edgeIPv6"`
	DoHBaseURL        string        `json:"dohBaseUrl"`
	DoHListen         string        `json:"dohListen"`
	SNIListen         string        `json:"sniListen"`
	OutboundProxy     string        `json:"outboundProxy"`
	UpstreamDNS       string        `json:"upstreamDns"`
	UDPEnabled        bool          `json:"udpEnabled"`
	UDPListen         string        `json:"udpListen"`
	DoTEnabled        bool          `json:"dotEnabled"`
	DoTListen         string        `json:"dotListen"`
	DoTCertFile       string        `json:"dotCertFile"`
	DoTKeyFile        string        `json:"dotKeyFile"`
	DoTBaseDomain     string        `json:"dotBaseDomain"`
	RateLimitRPS      int           `json:"rateLimitRps"`
	MaxConnsPerIP     int           `json:"maxConnsPerIp"`
	IdleTimeoutSec    int           `json:"idleTimeoutSec"`
	CacheTTLSec       int           `json:"cacheTtlSec"`
	CacheMaxEntries   int           `json:"cacheMaxEntries"`
	ResponseTTLSec    int           `json:"responseTtlSec"`
	CoreTunnelIP      string        `json:"coreTunnelIp"`
	EnabledPacks      []string      `json:"enabledPacks"`
	CustomDomains     []string      `json:"customDomains"`
	UploadedDomains   []string      `json:"uploadedDomains"`
	ExternalListURL   string        `json:"externalListUrl"`
	ExternalDomains   []string      `json:"externalDomains"`
	ExternalUpdatedAt int64         `json:"externalUpdatedAt"`
	IPWhitelist       []string      `json:"ipWhitelist"`
	Clients           []ClientEntry `json:"clients"`
}

// DefaultConfig returns safe, disabled-by-default Smart DNS settings.
func DefaultConfig() Config {
	return Config{
		Enabled:         false,
		EdgeIPv4:        "",
		EdgeIPv6:        "",
		DoHBaseURL:      "",
		DoHListen:       "",
		SNIListen:       ":8443",
		OutboundProxy:   "",
		UpstreamDNS:     "1.1.1.1:53",
		UDPEnabled:      false,
		UDPListen:       ":5353",
		DoTEnabled:      false,
		DoTListen:       ":853",
		DoTCertFile:     "",
		DoTKeyFile:      "",
		DoTBaseDomain:   "",
		RateLimitRPS:    30,
		MaxConnsPerIP:   32,
		IdleTimeoutSec:  120,
		CacheTTLSec:     300,
		CacheMaxEntries: 4096,
		ResponseTTLSec:  60,
		CoreTunnelIP:    "",
		EnabledPacks:    []string{"ai", "dev"},
		CustomDomains:   []string{},
		UploadedDomains: []string{},
		ExternalListURL: "",
		ExternalDomains: []string{},
		IPWhitelist:     []string{"127.0.0.1/32"},
		Clients:         []ClientEntry{},
	}
}

// GenerateToken returns a cryptographically random 24-hex DoH client token.
func GenerateToken() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "sdns_fallback"
	}
	return hex.EncodeToString(b)
}

// Clone returns a deep copy of Config.
func (c Config) Clone() Config {
	out := c
	if c.EnabledPacks != nil {
		out.EnabledPacks = append([]string(nil), c.EnabledPacks...)
	}
	if c.CustomDomains != nil {
		out.CustomDomains = append([]string(nil), c.CustomDomains...)
	}
	if c.UploadedDomains != nil {
		out.UploadedDomains = append([]string(nil), c.UploadedDomains...)
	}
	if c.ExternalDomains != nil {
		out.ExternalDomains = append([]string(nil), c.ExternalDomains...)
	}
	if c.IPWhitelist != nil {
		out.IPWhitelist = append([]string(nil), c.IPWhitelist...)
	}
	if c.Clients != nil {
		out.Clients = append([]ClientEntry(nil), c.Clients...)
	}
	return out
}

// Normalize clamps numeric bounds, trims whitespace, validates IPs, and deduplicates lists.
func (c *Config) Normalize() {
	c.EdgeIPv4 = strings.TrimSpace(c.EdgeIPv4)
	if c.EdgeIPv4 != "" {
		ip := net.ParseIP(c.EdgeIPv4)
		if ip == nil || ip.To4() == nil {
			c.EdgeIPv4 = ""
		} else {
			c.EdgeIPv4 = ip.To4().String()
		}
	}
	c.EdgeIPv6 = strings.TrimSpace(c.EdgeIPv6)
	if c.EdgeIPv6 != "" {
		ip := net.ParseIP(c.EdgeIPv6)
		if ip == nil || ip.To4() != nil {
			c.EdgeIPv6 = ""
		} else {
			c.EdgeIPv6 = ip.String()
		}
	}
	c.DoHBaseURL = strings.TrimRight(strings.TrimSpace(c.DoHBaseURL), "/")
	c.DoHListen = strings.TrimSpace(c.DoHListen)
	c.SNIListen = strings.TrimSpace(c.SNIListen)
	if c.SNIListen == "" {
		c.SNIListen = ":8443"
	}
	c.OutboundProxy = strings.TrimSpace(c.OutboundProxy)
	c.UpstreamDNS = strings.TrimSpace(c.UpstreamDNS)
	if c.UpstreamDNS == "" {
		c.UpstreamDNS = "1.1.1.1:53"
	}
	if !strings.Contains(c.UpstreamDNS, ":") {
		c.UpstreamDNS = c.UpstreamDNS + ":53"
	}
	c.UDPListen = strings.TrimSpace(c.UDPListen)
	if c.UDPListen == "" {
		c.UDPListen = ":5353"
	}
	c.DoTListen = strings.TrimSpace(c.DoTListen)
	if c.DoTListen == "" {
		c.DoTListen = ":853"
	}
	c.DoTCertFile = strings.TrimSpace(c.DoTCertFile)
	c.DoTKeyFile = strings.TrimSpace(c.DoTKeyFile)
	c.DoTBaseDomain = strings.Trim(strings.ToLower(strings.TrimSpace(c.DoTBaseDomain)), ".")
	c.CoreTunnelIP = strings.TrimSpace(c.CoreTunnelIP)
	c.ExternalListURL = strings.TrimSpace(c.ExternalListURL)

	if c.RateLimitRPS < 1 {
		c.RateLimitRPS = 30
	} else if c.RateLimitRPS > 5000 {
		c.RateLimitRPS = 5000
	}
	if c.MaxConnsPerIP < 1 {
		c.MaxConnsPerIP = 32
	} else if c.MaxConnsPerIP > 1024 {
		c.MaxConnsPerIP = 1024
	}
	if c.IdleTimeoutSec < 10 {
		c.IdleTimeoutSec = 120
	} else if c.IdleTimeoutSec > 3600 {
		c.IdleTimeoutSec = 3600
	}
	if c.CacheTTLSec < 10 {
		c.CacheTTLSec = 300
	} else if c.CacheTTLSec > 86400 {
		c.CacheTTLSec = 86400
	}
	if c.CacheMaxEntries < 64 {
		c.CacheMaxEntries = 4096
	} else if c.CacheMaxEntries > 100000 {
		c.CacheMaxEntries = 100000
	}
	if c.ResponseTTLSec < 5 {
		c.ResponseTTLSec = 60
	} else if c.ResponseTTLSec > 3600 {
		c.ResponseTTLSec = 3600
	}

	c.EnabledPacks = normalizePackIDs(c.EnabledPacks)
	c.CustomDomains = NormalizeDomainSlice(c.CustomDomains)
	c.UploadedDomains = NormalizeDomainSlice(c.UploadedDomains)
	c.ExternalDomains = NormalizeDomainSlice(c.ExternalDomains)
	c.IPWhitelist = normalizeWhitelist(c.IPWhitelist)

	seenTokens := make(map[string]struct{}, len(c.Clients))
	cleanClients := make([]ClientEntry, 0, len(c.Clients))
	for _, cl := range c.Clients {
		cl.Token = strings.TrimSpace(cl.Token)
		if cl.Token == "" {
			cl.Token = GenerateToken()
		}
		if _, exists := seenTokens[cl.Token]; exists {
			continue
		}
		seenTokens[cl.Token] = struct{}{}
		cl.Name = strings.TrimSpace(cl.Name)
		if cl.Name == "" {
			cl.Name = "Client"
		}
		cleanClients = append(cleanClients, cl)
	}
	c.Clients = cleanClients
}

func normalizePackIDs(ids []string) []string {
	valid := make(map[string]struct{}, len(builtinPacks))
	for _, p := range builtinPacks {
		valid[p.ID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if _, ok := valid[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func normalizeWhitelist(entries []string) []string {
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, len(entries))
	for _, raw := range entries {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "/") {
			if _, ipNet, err := net.ParseCIDR(raw); err == nil {
				s := ipNet.String()
				if _, dup := seen[s]; !dup {
					seen[s] = struct{}{}
					out = append(out, s)
				}
			}
			continue
		}
		if ip := net.ParseIP(raw); ip != nil {
			s := ip.String()
			if ip.To4() != nil {
				s = s + "/32"
			} else {
				s = s + "/128"
			}
			if _, dup := seen[s]; !dup {
				seen[s] = struct{}{}
				out = append(out, s)
			}
		}
	}
	return out
}
