package xray

import (
	"encoding/json"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/util/json_util"
)

func makeConfig() *Config {
	return &Config{
		LogConfig:       json_util.RawMessage(`{"loglevel":"warning"}`),
		RouterConfig:    json_util.RawMessage(`{}`),
		OutboundConfigs: json_util.RawMessage(`[]`),
		Policy:          json_util.RawMessage(`{}`),
		API:             json_util.RawMessage(`{}`),
		Stats:           json_util.RawMessage(`{}`),
		Metrics:         json_util.RawMessage(`{}`),
		InboundConfigs: []InboundConfig{
			{
				Port:     1080,
				Protocol: "vless",
				Tag:      "inbound-1080",
				Listen:   json_util.RawMessage(`"0.0.0.0"`),
				Settings: json_util.RawMessage(`{"clients":[]}`),
			},
		},
	}
}

func TestConfigEquals_IdenticalConfigs(t *testing.T) {
	a := makeConfig()
	b := makeConfig()
	if !a.Equals(b) {
		t.Fatal("two identical configs should be Equals")
	}
}

func TestConfigEquals_DifferentInboundCount(t *testing.T) {
	a := makeConfig()
	b := makeConfig()
	b.InboundConfigs = append(b.InboundConfigs, InboundConfig{Port: 2080, Protocol: "vmess", Tag: "inbound-2080"})
	if a.Equals(b) {
		t.Fatal("configs with different inbound counts should not be Equals")
	}
}

func TestConfigEquals_DifferentInboundContent(t *testing.T) {
	a := makeConfig()
	b := makeConfig()
	b.InboundConfigs[0].Port = 9999
	if a.Equals(b) {
		t.Fatal("config with changed inbound port should not be Equals")
	}
}

func TestConfigEquals_DifferentLogConfig(t *testing.T) {
	a := makeConfig()
	b := makeConfig()
	b.LogConfig = json_util.RawMessage(`{"loglevel":"debug"}`)
	if a.Equals(b) {
		t.Fatal("config with changed log section should not be Equals")
	}
}

func TestConfigEquals_RawSectionsCompared(t *testing.T) {
	fields := []struct {
		name    string
		mutator func(c *Config)
	}{
		{"RouterConfig", func(c *Config) { c.RouterConfig = json_util.RawMessage(`{"changed":true}`) }},
		{"DNSConfig", func(c *Config) { c.DNSConfig = json_util.RawMessage(`{"servers":["1.1.1.1"]}`) }},
		{"OutboundConfigs", func(c *Config) { c.OutboundConfigs = json_util.RawMessage(`[{"tag":"x"}]`) }},
		{"Transport", func(c *Config) { c.Transport = json_util.RawMessage(`{"x":1}`) }},
		{"Policy", func(c *Config) { c.Policy = json_util.RawMessage(`{"levels":{}}`) }},
		{"API", func(c *Config) { c.API = json_util.RawMessage(`{"tag":"api"}`) }},
		{"Stats", func(c *Config) { c.Stats = json_util.RawMessage(`{"on":true}`) }},
		{"Reverse", func(c *Config) { c.Reverse = json_util.RawMessage(`{"bridges":[]}`) }},
		{"FakeDNS", func(c *Config) { c.FakeDNS = json_util.RawMessage(`[]`) }},
		{"Metrics", func(c *Config) { c.Metrics = json_util.RawMessage(`{"tag":"m"}`) }},
	}
	for _, f := range fields {
		t.Run(f.name, func(t *testing.T) {
			a := makeConfig()
			b := makeConfig()
			f.mutator(b)
			if a.Equals(b) {
				t.Fatalf("mutating %s should break Equals", f.name)
			}
		})
	}
}

func TestNormalizeOutboundSettingsFlatPassthrough(t *testing.T) {
	raw := json_util.RawMessage(`[{"protocol":"vmess","settings":{"address":"1.2.3.4","port":443,"id":"11111111-1111-1111-1111-111111111111","security":"auto"}}]`)
	got := NormalizeOutboundsJSON(raw)
	if string(got) != string(raw) {
		t.Fatalf("expected byte-identical passthrough, got:\n%s", string(got))
	}
}

func TestNormalizeOutboundSettingsVmessLegacyVnext(t *testing.T) {
	raw := json_util.RawMessage(`[{"protocol":"vmess","settings":{"vnext":[{"address":"1.2.3.4","port":443,"users":[{"id":"11111111-1111-1111-1111-111111111111","security":"auto","level":0}]}]}}]`)
	got := NormalizeOutboundsJSON(raw)
	var out []map[string]any
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	s := out[0]["settings"].(map[string]any)
	if _, exists := s["vnext"]; exists {
		t.Fatal("expected vnext to be removed")
	}
	if s["address"] != "1.2.3.4" || s["port"] != float64(443) || s["id"] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("unexpected vmess settings: %#v", s)
	}
}

func TestNormalizeOutboundSettingsLegacyServers(t *testing.T) {
	cases := []struct {
		proto string
		raw   string
		key   string
		want  any
	}{
		{"trojan", `[{"protocol":"trojan","settings":{"servers":[{"address":"1.2.3.5","port":443,"password":"pw"}]}}]`, "password", "pw"},
		{"shadowsocks", `[{"protocol":"shadowsocks","settings":{"servers":[{"address":"1.2.3.6","port":8388,"method":"aes-256-gcm","password":"pw","uot":true}]}}]`, "method", "aes-256-gcm"},
		{"socks", `[{"protocol":"socks","settings":{"servers":[{"address":"1.2.3.7","port":1080,"users":[{"user":"u1","pass":"p1"}]}]}}]`, "user", "u1"},
		{"http", `[{"protocol":"http","settings":{"servers":[{"address":"1.2.3.8","port":8080,"users":[]}]}}]`, "port", float64(8080)},
	}
	for _, tc := range cases {
		t.Run(tc.proto, func(t *testing.T) {
			var out []map[string]any
			if err := json.Unmarshal(NormalizeOutboundsJSON(json_util.RawMessage(tc.raw)), &out); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			s := out[0]["settings"].(map[string]any)
			if _, exists := s["servers"]; exists {
				t.Fatal("expected servers to be removed")
			}
			if s[tc.key] != tc.want {
				t.Fatalf("got %v=%v, want %v", tc.key, s[tc.key], tc.want)
			}
		})
	}
}
