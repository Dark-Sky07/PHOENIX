package xray

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildFinalMaskEmpty(t *testing.T) {
	m, err := BuildFinalMaskMap(FinalMaskConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil {
		t.Fatalf("expected nil map for empty config, got %#v", m)
	}

	raw, err := BuildFinalMaskJSON(FinalMaskConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if raw != "" {
		t.Fatalf("expected empty JSON string for empty config, got %q", raw)
	}
}

func TestBuildFinalMaskRoundTripJSON(t *testing.T) {
	cfg := FinalMaskConfig{
		UDPHop: &UDPHopConfig{
			Ports:    "20000-20010,30000",
			Interval: "5-15",
		},
		XDNS: &XDNSConfig{
			Domains:  []string{"dns.example.com", "sub.example.org"},
			Resolver: "1.1.1.1:53",
			Mode:     "txt",
			Label:    "fm",
		},
		XICMP: &XICMPConfig{
			ID:          42,
			IntervalMs:  250,
			PayloadSize: 512,
			Mode:        "echo",
		},
		Lua: &LuaScriptSpec{
			Enabled: true,
			Name:    "obfs_v1.lua",
			Inline:  "return function(pkt) return pkt end",
		},
	}

	raw, err := BuildFinalMaskJSON(cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if raw == "" {
		t.Fatal("expected non-empty JSON output")
	}

	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("failed to unmarshal finalmask JSON: %v", err)
	}

	quicParams, ok := decoded["quicParams"].(map[string]any)
	if !ok {
		t.Fatalf("expected quicParams object, got %#v", decoded["quicParams"])
	}
	hop, ok := quicParams["udpHop"].(map[string]any)
	if !ok {
		t.Fatalf("expected udpHop object, got %#v", quicParams["udpHop"])
	}
	if hop["ports"] != "20000-20010,30000" {
		t.Fatalf("unexpected udpHop.ports: %#v", hop["ports"])
	}
	if hop["interval"] != "5-15" {
		t.Fatalf("unexpected udpHop.interval: %#v", hop["interval"])
	}

	udp, ok := decoded["udp"].([]any)
	if !ok || len(udp) != 3 {
		t.Fatalf("expected 3 udp mask entries, got %#v", decoded["udp"])
	}
	types := make([]string, 0, len(udp))
	for _, entry := range udp {
		obj, ok := entry.(map[string]any)
		if !ok {
			t.Fatalf("expected udp entry map, got %#v", entry)
		}
		typ, _ := obj["type"].(string)
		types = append(types, typ)
	}
	if strings.Join(types, ",") != "xdns,xicmp,lua" {
		t.Fatalf("unexpected udp mask types order: %v", types)
	}
}

func TestValidateUDPHopPortsInvalid(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"0",
		"65536",
		"5000-4000",
		"1-2-3",
		"80,,90",
		"abc",
	}
	for _, ports := range cases {
		if err := ValidateUDPHopPorts(ports); err == nil {
			t.Errorf("expected error for invalid udphop ports %q, got nil", ports)
		}
	}
}

func TestBuildFinalMaskInvalidXDNSDomain(t *testing.T) {
	cases := []string{
		"",
		"-bad.example.com",
		"bad domain.com",
		"bad_domain!.com",
	}
	for _, domain := range cases {
		_, err := BuildFinalMaskMap(FinalMaskConfig{
			XDNS: &XDNSConfig{Domains: []string{domain}},
		})
		if err == nil {
			t.Errorf("expected error for invalid xdns domain %q, got nil", domain)
		}
	}
}

func TestValidateLuaScriptSpecPathTraversal(t *testing.T) {
	cases := []string{
		"../evil.lua",
		"sub/evil.lua",
		`..\evil.lua`,
		"evil.txt",
	}
	for _, name := range cases {
		err := ValidateLuaScriptSpec(&LuaScriptSpec{
			Enabled: true,
			Name:    name,
		})
		if err == nil {
			t.Errorf("expected error for invalid lua script name %q, got nil", name)
		}
	}
}

func TestValidateLuaScriptSpecForbiddenPrimitives(t *testing.T) {
	cases := []string{
		`os.execute("id")`,
		`io.popen("ls")`,
		`package.loadlib("x.so", "init")`,
		`loadfile("evil.lua")`,
		`dofile("evil.lua")`,
	}
	for _, inline := range cases {
		err := ValidateLuaScriptSpec(&LuaScriptSpec{
			Enabled: true,
			Inline:  inline,
		})
		if err == nil {
			t.Errorf("expected error for forbidden lua snippet %q, got nil", inline)
		}
	}
}
