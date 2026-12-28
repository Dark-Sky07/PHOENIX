package smartdns

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ParseTLSSNI extracts the Server Name Indication hostname from a TLS ClientHello
// record without decrypting traffic. Returns ("", false) for non-TLS or malformed input.
func ParseTLSSNI(data []byte) (string, bool) {
	if len(data) < 5 || data[0] != 0x16 { // Handshake record
		return "", false
	}
	recLen := int(binary.BigEndian.Uint16(data[3:5]))
	if recLen <= 0 || 5+recLen > len(data) {
		return "", false
	}
	hs := data[5 : 5+recLen]
	if len(hs) < 4 || hs[0] != 0x01 { // ClientHello
		return "", false
	}
	hsLen := (int(hs[1]) << 16) | (int(hs[2]) << 8) | int(hs[3])
	if hsLen <= 0 || 4+hsLen > len(hs) {
		return "", false
	}
	p := 4
	// Legacy version (2) + Random (32)
	if p+34 > len(hs) {
		return "", false
	}
	p += 34
	// Session ID
	if p+1 > len(hs) {
		return "", false
	}
	sidLen := int(hs[p])
	p += 1 + sidLen
	// Cipher suites
	if p+2 > len(hs) {
		return "", false
	}
	csLen := int(binary.BigEndian.Uint16(hs[p : p+2]))
	p += 2 + csLen
	// Compression methods
	if p+1 > len(hs) {
		return "", false
	}
	cmLen := int(hs[p])
	p += 1 + cmLen
	// Extensions
	if p+2 > len(hs) {
		return "", false
	}
	extTotal := int(binary.BigEndian.Uint16(hs[p : p+2]))
	p += 2
	if p+extTotal > len(hs) {
		extTotal = len(hs) - p
	}
	end := p + extTotal
	for p+4 <= end {
		extType := binary.BigEndian.Uint16(hs[p : p+2])
		extLen := int(binary.BigEndian.Uint16(hs[p+2 : p+4]))
		p += 4
		if p+extLen > end {
			return "", false
		}
		if extType == 0x0000 && extLen >= 5 { // server_name
			listLen := int(binary.BigEndian.Uint16(hs[p : p+2]))
			sp := p + 2
			listEnd := sp + listLen
			if listEnd > p+extLen {
				listEnd = p + extLen
			}
			for sp+3 <= listEnd {
				nameType := hs[sp]
				nameLen := int(binary.BigEndian.Uint16(hs[sp+1 : sp+3]))
				sp += 3
				if sp+nameLen > listEnd {
					return "", false
				}
				if nameType == 0 && nameLen > 0 {
					return strings.ToLower(string(hs[sp : sp+nameLen])), true
				}
				sp += nameLen
			}
		}
		p += extLen
	}
	return "", false
}

// ParseHTTPHost extracts the Host header from a plain HTTP/1.x request prefix.
func ParseHTTPHost(data []byte) (string, bool) {
	if len(data) < 8 {
		return "", false
	}
	text := string(data)
	for _, line := range strings.Split(text, "\r\n") {
		if len(line) > 5 && strings.EqualFold(line[:5], "host:") {
			host := strings.TrimSpace(line[5:])
			if host == "" {
				return "", false
			}
			if h, _, err := net.SplitHostPort(host); err == nil {
				return strings.ToLower(h), true
			}
			return strings.ToLower(host), true
		}
	}
	return "", false
}

type sniProxy struct {
	mgr      *Manager
	listener net.Listener
	done     chan struct{}
	mu       sync.Mutex
	connsIP  map[string]int
	active   atomic.Int64
}

func startSNIProxy(mgr *Manager, addr string) (*sniProxy, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	p := &sniProxy{
		mgr:      mgr,
		listener: ln,
		done:     make(chan struct{}),
		connsIP:  make(map[string]int),
	}
	go p.serve()
	return p, nil
}

func (p *sniProxy) stop() {
	select {
	case <-p.done:
		return
	default:
		close(p.done)
	}
	_ = p.listener.Close()
}

func (p *sniProxy) serve() {
	for {
		conn, err := p.listener.Accept()
		if err != nil {
			select {
			case <-p.done:
				return
			default:
				continue
			}
		}
		go p.handleConn(conn)
	}
}

func (p *sniProxy) acquireIP(ip string, limit int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connsIP[ip] >= limit {
		return false
	}
	p.connsIP[ip]++
	return true
}

func (p *sniProxy) releaseIP(ip string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connsIP[ip] <= 1 {
		delete(p.connsIP, ip)
	} else {
		p.connsIP[ip]--
	}
}

func (p *sniProxy) handleConn(clientConn net.Conn) {
	defer clientConn.Close()
	cfg := p.mgr.snapshotConfig()
	clientIP := remoteIPOnly(clientConn.RemoteAddr())

	if !p.mgr.allowRate(clientIP, cfg.RateLimitRPS) {
		p.mgr.blockedCount.Add(1)
		return
	}
	if !p.acquireIP(clientIP, cfg.MaxConnsPerIP) {
		p.mgr.blockedCount.Add(1)
		return
	}
	defer p.releaseIP(clientIP)

	p.active.Add(1)
	defer p.active.Add(-1)

	_ = clientConn.SetReadDeadline(time.Now().Add(8 * time.Second))
	buf := make([]byte, 4096)
	n, err := clientConn.Read(buf)
	if err != nil || n == 0 {
		return
	}
	prefix := buf[:n]

	var host string
	var port string
	if sni, ok := ParseTLSSNI(prefix); ok {
		host = sni
		port = "443"
	} else if httpHost, ok := ParseHTTPHost(prefix); ok {
		host = httpHost
		port = "80"
	} else {
		p.mgr.blockedCount.Add(1)
		return
	}

	// Strict Allowlist-only enforcement: never act as an open proxy.
	match := p.mgr.matcher.TestDomain(host)
	if !match.Matched {
		p.mgr.blockedCount.Add(1)
		return
	}

	target := net.JoinHostPort(match.Domain, port)
	dialCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	upstreamConn, err := dialOutbound(dialCtx, cfg.OutboundProxy, target)
	if err != nil {
		return
	}
	defer upstreamConn.Close()

	idle := time.Duration(cfg.IdleTimeoutSec) * time.Second
	_ = clientConn.SetDeadline(time.Now().Add(idle))
	_ = upstreamConn.SetDeadline(time.Now().Add(idle))

	if _, err := upstreamConn.Write(prefix); err != nil {
		return
	}
	p.mgr.recordBytes(clientIP, int64(n), 0)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		written, _ := io.Copy(upstreamConn, clientConn)
		if written > 0 {
			p.mgr.recordBytes(clientIP, written, 0)
		}
		if tc, ok := upstreamConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		written, _ := io.Copy(clientConn, upstreamConn)
		if written > 0 {
			p.mgr.recordBytes(clientIP, 0, written)
		}
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	wg.Wait()
}

func remoteIPOnly(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err == nil {
		return host
	}
	return addr.String()
}

// dialOutbound dials target directly or via an optional SOCKS5 / HTTP proxy URL
// (for routing Smart DNS traffic through a local WARP / WireGuard outbound).
func dialOutbound(ctx context.Context, proxyRaw string, target string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	proxyRaw = strings.TrimSpace(proxyRaw)
	if proxyRaw == "" {
		return d.DialContext(ctx, "tcp", target)
	}
	u, err := url.Parse(proxyRaw)
	if err != nil {
		return nil, fmt.Errorf("invalid outbound proxy URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	proxyAddr := u.Host
	if proxyAddr == "" {
		return nil, errors.New("outbound proxy host is empty")
	}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	switch scheme {
	case "socks5", "socks5h":
		if err := socks5Handshake(conn, target, u.User); err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	case "http", "https":
		if err := httpConnectHandshake(conn, target); err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("unsupported outbound proxy scheme: %s", scheme)
	}
}

func socks5Handshake(conn net.Conn, target string, user *url.Userinfo) error {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	var port int
	if _, err := fmt.Sscanf(portStr, "%d", &port); err != nil || port < 1 || port > 65535 {
		return errors.New("invalid target port")
	}
	if len(host) > 255 {
		return errors.New("target hostname too long")
	}

	hasAuth := user != nil && user.Username() != ""
	if hasAuth {
		if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x02}); err != nil {
			return err
		}
	} else {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return err
		}
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return err
	}
	if resp[0] != 0x05 {
		return errors.New("invalid socks5 version response")
	}
	if resp[1] == 0x02 && hasAuth {
		username := user.Username()
		password, _ := user.Password()
		authReq := make([]byte, 0, 3+len(username)+len(password))
		authReq = append(authReq, 0x01, byte(len(username)))
		authReq = append(authReq, username...)
		authReq = append(authReq, byte(len(password)))
		authReq = append(authReq, password...)
		if _, err := conn.Write(authReq); err != nil {
			return err
		}
		authResp := make([]byte, 2)
		if _, err := io.ReadFull(conn, authResp); err != nil {
			return err
		}
		if authResp[1] != 0x00 {
			return errors.New("socks5 authentication failed")
		}
	} else if resp[1] != 0x00 {
		return errors.New("socks5 method rejected")
	}

	req := make([]byte, 0, 7+len(host))
	req = append(req, 0x05, 0x01, 0x00, 0x03, byte(len(host)))
	req = append(req, host...)
	req = append(req, byte(port>>8), byte(port&0xFF))
	if _, err := conn.Write(req); err != nil {
		return err
	}
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return err
	}
	if hdr[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed with code %d", hdr[1])
	}
	switch hdr[3] {
	case 0x01:
		_, err = io.CopyN(io.Discard, conn, 4+2)
	case 0x04:
		_, err = io.CopyN(io.Discard, conn, 16+2)
	case 0x03:
		l := make([]byte, 1)
		if _, err = io.ReadFull(conn, l); err == nil {
			_, err = io.CopyN(io.Discard, conn, int64(l[0])+2)
		}
	default:
		err = errors.New("unknown socks5 address type")
	}
	return err
}

func httpConnectHandshake(conn net.Conn, target string) error {
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	if _, err := conn.Write([]byte(req)); err != nil {
		return err
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.Contains(status, " 200 ") && !strings.Contains(status, " 200\r\n") {
		return fmt.Errorf("http proxy rejected CONNECT: %s", strings.TrimSpace(status))
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	return nil
}
