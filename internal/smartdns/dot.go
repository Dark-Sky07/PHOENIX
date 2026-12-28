package smartdns

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	dotMinMessageSize = 12
	dotMaxMessageSize = 65535
)

type dotServer struct {
	mgr      *Manager
	listener net.Listener
	wg       sync.WaitGroup
	done     chan struct{}
}

// ReadDoTFrame reads a single RFC 7858 length-prefixed DNS message from r.
func ReadDoTFrame(r io.Reader) ([]byte, error) {
	var lenBuf [2]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	msgLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	if msgLen < dotMinMessageSize || msgLen > dotMaxMessageSize {
		return nil, fmt.Errorf("invalid DoT frame length: %d", msgLen)
	}
	msg := make([]byte, msgLen)
	if _, err := io.ReadFull(r, msg); err != nil {
		return nil, err
	}
	return msg, nil
}

// WriteDoTFrame writes a single RFC 7858 length-prefixed DNS message to w.
func WriteDoTFrame(w io.Writer, msg []byte) error {
	if len(msg) < dotMinMessageSize || len(msg) > dotMaxMessageSize {
		return fmt.Errorf("invalid DoT message size: %d", len(msg))
	}
	frame := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(msg)))
	copy(frame[2:], msg)
	_, err := w.Write(frame)
	return err
}

// ExtractDoTTokenFromSNI extracts a single-label client token from an SNI
// hostname matching "<token>.<baseDomain>" (used by Android Private DNS and DoT).
func ExtractDoTTokenFromSNI(serverName, baseDomain string) string {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(serverName)), ".")
	base := strings.Trim(strings.ToLower(strings.TrimSpace(baseDomain)), ".")
	if host == "" || base == "" {
		return ""
	}
	suffix := "." + base
	if !strings.HasSuffix(host, suffix) {
		return ""
	}
	token := strings.TrimSuffix(host, suffix)
	if token == "" || strings.Contains(token, ".") || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}

func startDoTServer(m *Manager, cfg Config) (*dotServer, error) {
	if cfg.DoTCertFile == "" || cfg.DoTKeyFile == "" {
		return nil, errors.New("DoT enabled without cert/key files configured")
	}
	cert, err := tls.LoadX509KeyPair(cfg.DoTCertFile, cfg.DoTKeyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load DoT TLS certificate/key: %w", err)
	}
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}
	ln, err := tls.Listen("tcp", cfg.DoTListen, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to listen for DoT on %s: %w", cfg.DoTListen, err)
	}
	s := &dotServer{
		mgr:      m,
		listener: ln,
		done:     make(chan struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	return s, nil
}

func (s *dotServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
				continue
			}
		}
		s.wg.Add(1)
		go s.handleConn(conn)
	}
}

func (s *dotServer) handleConn(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()

	cfg := s.mgr.snapshotConfig()
	idleTimeout := time.Duration(cfg.IdleTimeoutSec) * time.Second
	if idleTimeout < 10*time.Second {
		idleTimeout = 60 * time.Second
	}

	clientIP := conn.RemoteAddr().String()
	if host, _, err := net.SplitHostPort(clientIP); err == nil {
		clientIP = host
	}

	var serverName string
	if tlsConn, ok := conn.(*tls.Conn); ok {
		_ = tlsConn.SetDeadline(time.Now().Add(10 * time.Second))
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		serverName = tlsConn.ConnectionState().ServerName
	}

	token := ExtractDoTTokenFromSNI(serverName, cfg.DoTBaseDomain)
	authenticatedByToken := false
	if token != "" && s.mgr.authorizeToken(token, clientIP) {
		authenticatedByToken = true
	} else if !s.mgr.isWhitelisted(clientIP) {
		s.mgr.blockedCount.Add(1)
		return
	}

	for {
		_ = conn.SetDeadline(time.Now().Add(idleTimeout))
		query, err := ReadDoTFrame(conn)
		if err != nil {
			return
		}
		curCfg := s.mgr.snapshotConfig()
		if !s.mgr.allowRate(clientIP, curCfg.RateLimitRPS) {
			s.mgr.blockedCount.Add(1)
			resp := BuildRCodeResponse(query, RCodeRefused)
			if wErr := WriteDoTFrame(conn, resp); wErr != nil {
				return
			}
			continue
		}
		if authenticatedByToken {
			if !s.mgr.authorizeToken(token, clientIP) {
				s.mgr.blockedCount.Add(1)
				return
			}
		} else if !s.mgr.isWhitelisted(clientIP) {
			s.mgr.blockedCount.Add(1)
			return
		}
		s.mgr.dotQueries.Add(1)
		resp := s.mgr.resolveDNS(query)
		if err := WriteDoTFrame(conn, resp); err != nil {
			return
		}
	}
}

func (s *dotServer) stop() {
	select {
	case <-s.done:
	default:
		close(s.done)
	}
	_ = s.listener.Close()
	s.wg.Wait()
}
