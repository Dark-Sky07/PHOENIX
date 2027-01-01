package xray

import (
	"testing"
	"encoding/json"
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
t.Fatalf("expected byte-identical passthrough, got:\n%s\nwant:\n%s", string(got), string(raw))
}
}

func TestNormalizeOutboundSettingsVmessLegacyVnext(t *testing.T) {
raw := json_util.RawMessage(`[{"protocol":"vmess","settings":{"vnext":[{"address":"1.2.3.4","port":443,"users":[{"id":"11111111-1111-1111-1111-111111111111","security":"auto","level":0}]}]}}]`)
got := NormalizeOutboundsJSON(raw)
var out []map[string]any
if err := json.Unmarshal(got, &out); err != nil {
t.Fatalf("unmarshal failed: %v", err)
}
s := out[0]["settings"].(map[string]any)
if _, exists := s["vnext"]; exists {
t.Fatal("expected vnext to be removed")
}
if s["address"] != "1.2.3.4" || s["port"] != float64(443) || s["id"] != "11111111-1111-1111-1111-111111111111" || s["security"] != "auto" || s["level"] != float64(0) {
t.Fatalf("unexpected flattened settings: %#v", s)
}
}

func TestNormalizeOutboundSettingsVlessLegacyVnext(t *testing.T) {
raw := json_util.RawMessage(`[{"protocol":"vless","settings":{"reverse":{"tag":"r1"},"vnext":[{"address":"1.2.3.5","port":443,"users":[{"id":"22222222-2222-2222-2222-222222222222","encryption":"none","flow":"xtls-rprx-vision"}]}]}}]`)
got := NormalizeOutboundsJSON(raw)
var out []map[string]any
if err := json.Unmarshal(got, &out); err != nil {
t.Fatalf("unmarshal failed: %v", err)
}
s := out[0]["settings"].(map[string]any)
if _, exists := s["vnext"]; exists {
t.Fatal("expected vnext to be removed")
}
if s["address"] != "1.2.3.5" || s["port"] != float64(443) || s["id"] != "22222222-2222-2222-2222-222222222222" || s["encryption"] != "none" || s["flow"] != "xtls-rprx-vision" {
t.Fatalf("unexpected flattened settings: %#v", s)
}
if _, ok := s["reverse"].(map[string]any); !ok {
t.Fatalf("expected reverse to be preserved: %#v", s)
}
}

func TestNormalizeOutboundSettingsLegacyServers(t *testing.T) {
t.Run("trojan", func(t *testing.T) {
s := map[string]any{"servers": []any{map[string]any{"address": "1.2.3.6", "port": float64(443), "password": "secret"}}}
if !NormalizeOutboundSettings("trojan", s) {
t.Fatal("expected trojan settings to be normalized")
}
if _, exists := s["servers"]; exists {
t.Fatal("expected servers to be removed")
}
if s["address"] != "1.2.3.6" || s["port"] != float64(443) || s["password"] != "secret" {
t.Fatalf("unexpected trojan settings: %#v", s)
}
})
t.Run("shadowsocks", func(t *testing.T) {
s := map[string]any{"servers": []any{map[string]any{"address": "1.2.3.7", "port": float64(8388), "method": "aes-256-gcm", "password": "pw", "uot": true, "UoTVersion": float64(2)}}}
if !NormalizeOutboundSettings("shadowsocks", s) {
t.Fatal("expected shadowsocks settings to be normalized")
}
if _, exists := s["servers"]; exists {
t.Fatal("expected servers to be removed")
}
if s["address"] != "1.2.3.7" || s["uot"] != true || s["UoTVersion"] != float64(2) {
t.Fatalf("unexpected shadowsocks settings: %#v", s)
}
})
t.Run("socks", func(t *testing.T) {
s := map[string]any{"servers": []any{map[string]any{"address": "1.2.3.8", "port": float64(1080), "users": []any{map[string]any{"user": "alice", "pass": "bob"}}}}}
if !NormalizeOutboundSettings("socks", s) {
t.Fatal("expected socks settings to be normalized")
}
if _, exists := s["servers"]; exists {
t.Fatal("expected servers to be removed")
}
if s["address"] != "1.2.3.8" || s["user"] != "alice" || s["pass"] != "bob" {
t.Fatalf("unexpected socks settings: %#v", s)
}
})
t.Run("http_empty_users", func(t *testing.T) {
s := map[string]any{"servers": []any{map[string]any{"address": "1.2.3.9", "port": float64(8080), "users": []any{}}}}
if !NormalizeOutboundSettings("http", s) {
t.Fatal("expected http settings to be normalized")
}
if _, exists := s["servers"]; exists {
t.Fatal("expected servers to be removed")
}
if _, exists := s["user"]; exists {
t.Fatal("expected user to be omitted for empty users")
}
if s["address"] != "1.2.3.9" || s["port"] != float64(8080) {
t.Fatalf("unexpected http settings: %#v", s)
}
})
}

func TestNormalizeOutboundsJSONMixed(t *testing.T) {
raw := json_util.RawMessage(`[{"tag":"direct","protocol":"freedom","settings":{}},{"tag":"vm","protocol":"vmess","settings":{"vnext":[{"address":"1.2.3.4","port":443,"users":[{"id":"33333333-3333-3333-3333-333333333333"}]}]}},{"tag":"tr","protocol":"trojan","settings":{"servers":[{"address":"1.2.3.6","port":443,"password":"pw"}]}}]`)
got := NormalizeOutboundsJSON(raw)
var out []map[string]any
if err := json.Unmarshal(got, &out); err != nil {
t.Fatalf("unmarshal failed: %v", err)
}
if len(out) != 3 {
t.Fatalf("expected 3 outbounds, got %d", len(out))
}
vm := out[1]["settings"].(map[string]any)
if _, exists := vm["vnext"]; exists || vm["address"] != "1.2.3.4" {
t.Fatalf("expected vmess normalized, got %#v", vm)
}
tr := out[2]["settings"].(map[string]any)
if _, exists := tr["servers"]; exists || tr["address"] != "1.2.3.6" {
t.Fatalf("expected trojan normalized, got %#v", tr)
}
}
