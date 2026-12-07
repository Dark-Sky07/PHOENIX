package singbox

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

type shadowCover struct {
	certificates map[string]*tls.Certificate
	listener     net.Listener
	server       *http.Server
	done         chan struct{}
	mu           sync.Mutex
}

func newShadowCover(instances []Instance) (*shadowCover, error) {
	certs := map[string]*tls.Certificate{}
	for _, inst := range instances {
		if inst.Protocol != ProtocolShadowTLS {
			continue
		}
		if inst.CoverHost == "" || inst.CertFile == "" || inst.KeyFile == "" {
			return nil, fmt.Errorf("ShadowTLS cover certificate is unavailable")
		}
		cert, e := tls.LoadX509KeyPair(inst.CertFile, inst.KeyFile)
		if e != nil {
			return nil, fmt.Errorf("load ShadowTLS managed certificate: %w", e)
		}
		if _, ok := certs[inst.CoverHost]; !ok {
			certs[inst.CoverHost] = &cert
		}
	}
	if len(certs) == 0 {
		return nil, nil
	}
	return &shadowCover{certificates: certs}, nil
}
func (c *shadowCover) start() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listener != nil {
		return nil
	}
	l, e := net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(ShadowTLSCoverPort)))
	if e != nil {
		return fmt.Errorf("listen ShadowTLS local cover: %w", e)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello == nil {
			return nil, errors.New("missing server name")
		}
		if cert := c.certificates[hello.ServerName]; cert != nil {
			return cert, nil
		}
		return nil, errors.New("unrecognized managed cover name")
	}}
	c.listener = tls.NewListener(l, cfg)
	c.done = make(chan struct{})
	c.server = &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		http.NotFound(w, r)
	})}
	go func() { _ = c.server.Serve(c.listener); close(c.done) }()
	return nil
}
func (c *shadowCover) stop() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listener == nil {
		return nil
	}
	_ = c.server.Close()
	if c.done != nil {
		select {
		case <-c.done:
		case <-time.After(3 * time.Second):
			return errors.New("ShadowTLS cover did not stop")
		}
	}
	c.listener = nil
	c.server = nil
	c.done = nil
	return nil
}
func shadowCoverPortAvailable() error {
	l, e := net.Listen("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(ShadowTLSCoverPort)))
	if e != nil {
		return fmt.Errorf("ShadowTLS local cover port %d is unavailable: %w", ShadowTLSCoverPort, e)
	}
	return l.Close()
}
