package singbox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/nativeprotocol"
)

// TestRenderedConfigChecksWithBundledSingBox validates the exact config shape
// against the pinned release-side build when CI provides its path. Normal unit
// test runs remain hermetic and exercise RenderConfig without an external core.
func TestRenderedConfigChecksWithBundledSingBox(t *testing.T) {
	binary := os.Getenv("PHOENIX_SING_BOX_BINARY")
	if binary == "" {
		t.Skip("PHOENIX_SING_BOX_BINARY is not set")
	}
	if info, err := os.Stat(binary); err != nil || info.IsDir() || info.Mode()&0111 == 0 {
		t.Fatalf("invalid PHOENIX_SING_BOX_BINARY %q: %v", binary, err)
	}

	dir := t.TempDir()
	certFile, keyFile := writeCheckCertificate(t, dir)
	panelCert := nativeprotocol.CertificateRef{Source: "panel"}
	instances := []Instance{
		{
			ID:       1,
			Tag:      "check-anytls",
			Protocol: ProtocolAnyTLS,
			Listen:   "127.0.0.1",
			Port:     24443,
			Settings: Settings{Certificate: panelCert, Clients: []Client{{Email: "anytls@example.test", Password: "anytls-password", Enable: true}}},
			CertFile: certFile,
			KeyFile:  keyFile,
		},
		{
			ID:       2,
			Tag:      "check-naive-quic",
			Protocol: ProtocolNaive,
			Listen:   "127.0.0.1",
			Port:     24444,
			Settings: Settings{Certificate: panelCert, Network: "udp", Clients: []Client{{Email: "naive@example.test", Password: "naive-password", Enable: true}}},
			CertFile: certFile,
			KeyFile:  keyFile,
		},
		{
			ID:        3,
			Tag:       "check-shadowtls",
			Protocol:  ProtocolShadowTLS,
			Listen:    "127.0.0.1",
			Port:      24445,
			Settings:  Settings{CoverCertificate: panelCert, Version: 3, Clients: []Client{{Email: "shadow@example.test", Password: "shadow-password", Enable: true}}},
			CertFile:  certFile,
			KeyFile:   keyFile,
			CoverHost: "cover.example.test",
		},
	}
	config, err := RenderConfig(instances)
	if err != nil {
		t.Fatalf("RenderConfig: %v", err)
	}
	configPath := filepath.Join(dir, "managed-native.json")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	checkBundledConfig(t, binary, configPath, "managed listener config")

	// A Naive subscription is consumed by a client, but validate its exact
	// generated outbound contract here as well. This proves the bundle contains
	// the explicit with_naive_outbound feature (and its colocated Cronet library)
	// instead of only accepting Naive server listeners.
	naiveOutboundPath := filepath.Join(dir, "naive-outbound.json")
	naiveOutbound := []byte(`{
  "outbounds": [
    {
      "type": "naive",
      "tag": "check-naive-outbound",
      "server": "127.0.0.1",
      "server_port": 443,
      "username": "naive@example.test",
      "password": "naive-password",
      "tls": { "enabled": true }
    }
  ],
  "route": { "final": "check-naive-outbound" }
}`)
	if err := os.WriteFile(naiveOutboundPath, naiveOutbound, 0600); err != nil {
		t.Fatalf("write naive outbound config: %v", err)
	}
	checkBundledConfig(t, binary, naiveOutboundPath, "Naive outbound config")
}

func checkBundledConfig(t *testing.T, binary, configPath, label string) {
	t.Helper()
	cmd := exec.Command(binary, "check", "-c", configPath)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bundled sing-box rejected %s: %v\n%s", label, err, output)
	}
}

func writeCheckCertificate(t *testing.T, dir string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	now := time.Now()
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "cover.example.test"},
		DNSNames:     []string{"cover.example.test"},
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatalf("write certificate: %v", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}
