package smartdns

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeAndParseDomainList(t *testing.T) {
	got := ParseDomainList("# comment\n*.OpenAI.com:443/v1\nhttps://claude.ai/chat\napi.githubcopilot.com, docker.io\n")
	want := []string{"api.githubcopilot.com", "claude.ai", "docker.io", "openai.com"}
	if len(got) != len(want) {
		t.Fatalf("len=%d want=%d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %q want %q", i, got[i], want[i])
		}
	}
}

func TestMatcherPacksAndCustomSources(t *testing.T) {
	cfg := DefaultConfig()
	cfg.EnabledPacks = []string{"ai"}
	cfg.CustomDomains = []string{"example-sanctioned.org"}
	cfg.UploadedDomains = []string{"uploaded.example"}
	cfg.ExternalDomains = []string{"external.example"}
	m := NewMatcher(&cfg)

	if r := m.TestDomain("api.openai.com"); !r.Matched || r.Source != "pack" || r.Pack != "ai" {
		t.Fatalf("expected ai pack match for api.openai.com, got %+v", r)
	}
	if r := m.TestDomain("sub.example-sanctioned.org"); !r.Matched || r.Source != "custom" {
		t.Fatalf("expected custom match, got %+v", r)
	}
	if r := m.TestDomain("a.uploaded.example"); !r.Matched || r.Source != "uploaded" {
		t.Fatalf("expected uploaded match, got %+v", r)
	}
	if r := m.TestDomain("a.external.example"); !r.Matched || r.Source != "external" {
		t.Fatalf("expected external match, got %+v", r)
	}
	if r := m.TestDomain("wikipedia.org"); r.Matched {
		t.Fatalf("expected wikipedia.org not to match, got %+v", r)
	}
}

func TestDNSCodecRewriteAndTTL(t *testing.T) {
	qBytes := EncodeQuery(0x1234, "api.openai.com", TypeA)
	hdr, q, err := ParseFirstQuestion(qBytes)
	if err != nil {
		t.Fatalf("ParseFirstQuestion: %v", err)
	}
	if hdr.ID != 0x1234 || q.Name != "api.openai.com" || q.QType != TypeA {
		t.Fatalf("unexpected header/question: %+v %+v", hdr, q)
	}
	resp, err := BuildAddressResponse(qBytes, q, net.ParseIP("185.10.20.30"), 60)
	if err != nil {
		t.Fatalf("BuildAddressResponse: %v", err)
	}
	rhdr, err := ParseHeader(resp)
	if err != nil || rhdr.ANCount != 1 {
		t.Fatalf("expected ANCount=1, got %+v err=%v", rhdr, err)
	}
	ip := net.IP(resp[len(resp)-4:])
	if ip.String() != "185.10.20.30" {
		t.Fatalf("expected rewritten IP 185.10.20.30, got %s", ip.String())
	}
	if ttl := ExtractMinTTL(resp, 300*time.Second); ttl != 60*time.Second {
		t.Fatalf("expected TTL 60s, got %v", ttl)
	}

	q6 := EncodeQuery(0x2222, "api.openai.com", TypeAAAA)
	_, q6Parsed, err := ParseFirstQuestion(q6)
	if err != nil {
		t.Fatalf("ParseFirstQuestion AAAA: %v", err)
	}
	resp6, err := BuildAddressResponse(q6, q6Parsed, net.ParseIP("2001:db8::1"), 90)
	if err != nil {
		t.Fatalf("BuildAddressResponse AAAA: %v", err)
	}
	ip6 := net.IP(resp6[len(resp6)-16:])
	if ip6.String() != "2001:db8::1" {
		t.Fatalf("expected rewritten IPv6 2001:db8::1, got %s", ip6.String())
	}
}

func TestParseTLSSNIAndHTTPHost(t *testing.T) {
	host := "api.openai.com"
	// Build minimal TLS ClientHello with SNI extension
	sniEntry := append([]byte{0x00, 0x00, byte(len(host))}, []byte(host)...)
	sniList := append([]byte{byte(len(sniEntry) >> 8), byte(len(sniEntry))}, sniEntry...)
	ext := append([]byte{0x00, 0x00, byte(len(sniList) >> 8), byte(len(sniList))}, sniList...)
	extBlock := append([]byte{byte(len(ext) >> 8), byte(len(ext))}, ext...)

	body := make([]byte, 0, 128)
	body = append(body, 0x03, 0x03)             // version
	body = append(body, make([]byte, 32)...)    // random
	body = append(body, 0x00)                   // session id len
	body = append(body, 0x00, 0x02, 0x13, 0x01) // cipher suites
	body = append(body, 0x01, 0x00)             // compression
	body = append(body, extBlock...)

	hs := make([]byte, 0, len(body)+4)
	hs = append(hs, 0x01, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	hs = append(hs, body...)

	rec := make([]byte, 0, len(hs)+5)
	rec = append(rec, 0x16, 0x03, 0x01, byte(len(hs)>>8), byte(len(hs)))
	rec = append(rec, hs...)

	got, ok := ParseTLSSNI(rec)
	if !ok || got != host {
		t.Fatalf("ParseTLSSNI got (%q, %v), want (%q, true)", got, ok, host)
	}

	httpGot, ok := ParseHTTPHost([]byte("GET / HTTP/1.1\r\nHost: Claude.AI:80\r\n\r\n"))
	if !ok || httpGot != "claude.ai" {
		t.Fatalf("ParseHTTPHost got (%q, %v), want (claude.ai, true)", httpGot, ok)
	}
}

func TestDoHTokenEnforcementAndRewrite(t *testing.T) {
	mgr := NewManager()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.SNIListen = ""
	cfg.EdgeIPv4 = "198.51.100.10"
	cfg.EnabledPacks = []string{"ai"}
	cfg.Clients = []ClientEntry{
		{Token: "validtok", Name: "Alice", Enabled: true, ExpiresAt: 0},
		{Token: "disabledtok", Name: "Bob", Enabled: false, ExpiresAt: 0},
		{Token: "expiredtok", Name: "Eve", Enabled: true, ExpiresAt: time.Now().Add(-time.Hour).UnixMilli()},
	}
	if err := mgr.Reload(cfg); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	defer mgr.Stop()

	q := base64.RawURLEncoding.EncodeToString(EncodeQuery(0x0102, "chatgpt.com", TypeA))

	// Valid token -> 200 and rewritten Edge IPv4
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/dns-query/validtok?dns="+q, nil)
	mgr.HandleDoH(rr, req, "validtok")
	if rr.Code != http.StatusOK {
		t.Fatalf("valid token status=%d want 200", rr.Code)
	}
	respIP := net.IP(rr.Body.Bytes()[len(rr.Body.Bytes())-4:]).String()
	if respIP != "198.51.100.10" {
		t.Fatalf("rewritten IP=%s want 198.51.100.10", respIP)
	}

	// Disabled / expired / unknown -> 403
	for _, tok := range []string{"disabledtok", "expiredtok", "unknown"} {
		r2 := httptest.NewRecorder()
		req2 := httptest.NewRequest(http.MethodGet, "/dns-query/"+tok+"?dns="+q, nil)
		mgr.HandleDoH(r2, req2, tok)
		if r2.Code != http.StatusForbidden {
			t.Fatalf("token %s status=%d want 403", tok, r2.Code)
		}
	}

	st := mgr.Stats()
	if st.DoHQueries != 1 || st.Rewritten != 1 || st.ActiveClients != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestConfigJSONRoundtripAndRelayScript(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.EdgeIPv4 = "198.51.100.20"
	cfg.CoreTunnelIP = "10.8.0.1"
	cfg.Normalize()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded Config
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.EdgeIPv4 != "198.51.100.20" || decoded.CoreTunnelIP != "10.8.0.1" {
		t.Fatalf("roundtrip mismatch: %+v", decoded)
	}
	script := GenerateIranRelayScript(&decoded)
	if !strings.Contains(script, "10.8.0.1") || !strings.Contains(script, "WARNING:") {
		t.Fatalf("relay script missing expected details:\n%s", script)
	}
	if len(binary.BigEndian.AppendUint16(nil, 1)) != 2 {
		t.Fatal("sanity check")
	}
}

func TestDoTFrameRoundtripAndSNIToken(t *testing.T) {
	q := EncodeQuery(0x4321, "api.openai.com", TypeA)
	var buf bytes.Buffer
	if err := WriteDoTFrame(&buf, q); err != nil {
		t.Fatalf("WriteDoTFrame: %v", err)
	}
	got, err := ReadDoTFrame(&buf)
	if err != nil {
		t.Fatalf("ReadDoTFrame: %v", err)
	}
	if !bytes.Equal(got, q) {
		t.Fatalf("DoT frame mismatch: got %x want %x", got, q)
	}

	if tok := ExtractDoTTokenFromSNI("AbC123.DNS.Example.COM.", "dns.example.com"); tok != "abc123" {
		t.Fatalf("expected token abc123, got %q", tok)
	}
	for _, bad := range []string{"a.b.dns.example.com", "dns.example.com", "abc123.other.org", ""} {
		if tok := ExtractDoTTokenFromSNI(bad, "dns.example.com"); tok != "" {
			t.Fatalf("expected empty token for %q, got %q", bad, tok)
		}
	}
}

func TestGenerateMobileConfigXMLAndEscaping(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DoHBaseURL = "https://dns.example.com"
	cfg.DoTEnabled = true
	cfg.DoTBaseDomain = "dns.example.com"
	client := ClientEntry{Token: "tok123abc", Name: "Alice & Bob <iPhone>", Enabled: true}

	data, filename, err := GenerateMobileConfig(&cfg, client, "")
	if err != nil {
		t.Fatalf("GenerateMobileConfig: %v", err)
	}
	if !strings.HasSuffix(filename, ".mobileconfig") || strings.ContainsAny(filename, " &<>") {
		t.Fatalf("unsafe filename: %q", filename)
	}
	body := string(data)
	if !strings.Contains(body, "https://dns.example.com/dns-query/tok123abc") {
		t.Fatalf("missing DoH ServerURL in profile")
	}
	if !strings.Contains(body, "tok123abc.dns.example.com") {
		t.Fatalf("missing DoT ServerName in profile")
	}
	if !strings.Contains(body, "Alice &amp; Bob &lt;iPhone&gt;") {
		t.Fatalf("expected XML-escaped display name, got:\n%s", body)
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("invalid XML in mobileconfig: %v", err)
		}
	}
}

func TestDDNSUpdateValidationAndRateLimit(t *testing.T) {
	mgr := NewManager()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.SNIListen = ""
	cfg.Clients = []ClientEntry{
		{Token: "ddnstok", Name: "Home", Enabled: true},
		{Token: "offtok", Name: "Disabled", Enabled: false},
	}
	if err := mgr.Reload(cfg); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	defer mgr.Stop()

	res, code, err := mgr.UpdateClientDDNS("ddnstok", "203.0.113.5", "127.0.0.1")
	if err != nil || code != http.StatusOK || !res.OK || res.IP != "203.0.113.5" {
		t.Fatalf("unexpected DDNS result: res=%+v code=%d err=%v", res, code, err)
	}
	if !mgr.isWhitelisted("203.0.113.5") {
		t.Fatalf("expected updated DDNS IP to be whitelisted")
	}
	if _, code, err := mgr.UpdateClientDDNS("ddnstok", "203.0.113.6", "127.0.0.1"); err == nil || code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 rate limit, got code=%d err=%v", code, err)
	}
	if _, code, err := mgr.UpdateClientDDNS("ddnstok", "not-an-ip", "127.0.0.1"); err == nil || code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid IP, got code=%d err=%v", code, err)
	}
	if _, code, err := mgr.UpdateClientDDNS("offtok", "203.0.113.9", "127.0.0.1"); err == nil || code != http.StatusForbidden {
		t.Fatalf("expected 403 disabled token, got code=%d err=%v", code, err)
	}
}

func TestRelayScriptWithDoTEnabled(t *testing.T) {
	cfg := DefaultConfig()
	cfg.EdgeIPv4 = "198.51.100.20"
	cfg.CoreTunnelIP = "10.8.0.1"
	cfg.DoTEnabled = true
	cfg.DoTListen = ":853"
	script := GenerateIranRelayScript(&cfg)
	if !strings.Contains(script, "phoenix-smartdns-dot-relay.service") || !strings.Contains(script, "EDGE_DOT_PORT=\"853\"") {
		t.Fatalf("expected DoT relay service in script:\n%s", script)
	}
}
