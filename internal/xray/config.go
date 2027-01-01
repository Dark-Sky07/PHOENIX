package xray

import (
	"bytes"
	"encoding/json"
	"github.com/Dark-Sky07/phoenix/internal/util/json_util"
)

// Config represents the complete Xray configuration structure.
// It contains all sections of an Xray config file including inbounds, outbounds, routing, etc.
type Config struct {
	LogConfig        json_util.RawMessage `json:"log"`
	RouterConfig     json_util.RawMessage `json:"routing"`
	DNSConfig        json_util.RawMessage `json:"dns,omitempty"`
	InboundConfigs   []InboundConfig      `json:"inbounds"`
	OutboundConfigs  json_util.RawMessage `json:"outbounds"`
	Transport        json_util.RawMessage `json:"transport,omitempty"`
	Policy           json_util.RawMessage `json:"policy"`
	API              json_util.RawMessage `json:"api"`
	Stats            json_util.RawMessage `json:"stats"`
	Reverse          json_util.RawMessage `json:"reverse,omitempty"`
	FakeDNS          json_util.RawMessage `json:"fakedns,omitempty"`
	Observatory      json_util.RawMessage `json:"observatory,omitempty"`
	BurstObservatory json_util.RawMessage `json:"burstObservatory,omitempty"`
	Metrics          json_util.RawMessage `json:"metrics"`
	Geodata          json_util.RawMessage `json:"geodata,omitempty"`
}

// Equals compares two Config instances for deep equality.
func (c *Config) Equals(other *Config) bool {
	if len(c.InboundConfigs) != len(other.InboundConfigs) {
		return false
	}
	for i, inbound := range c.InboundConfigs {
		if !inbound.Equals(&other.InboundConfigs[i]) {
			return false
		}
	}
	if !bytes.Equal(c.LogConfig, other.LogConfig) {
		return false
	}
	if !bytes.Equal(c.RouterConfig, other.RouterConfig) {
		return false
	}
	if !bytes.Equal(c.DNSConfig, other.DNSConfig) {
		return false
	}
	if !bytes.Equal(c.OutboundConfigs, other.OutboundConfigs) {
		return false
	}
	if !bytes.Equal(c.Transport, other.Transport) {
		return false
	}
	if !bytes.Equal(c.Policy, other.Policy) {
		return false
	}
	if !bytes.Equal(c.API, other.API) {
		return false
	}
	if !bytes.Equal(c.Stats, other.Stats) {
		return false
	}
	if !bytes.Equal(c.Reverse, other.Reverse) {
		return false
	}
	if !bytes.Equal(c.FakeDNS, other.FakeDNS) {
		return false
	}
	if !bytes.Equal(c.Observatory, other.Observatory) {
		return false
	}
	if !bytes.Equal(c.BurstObservatory, other.BurstObservatory) {
		return false
	}
	if !bytes.Equal(c.Metrics, other.Metrics) {
		return false
	}
	if !bytes.Equal(c.Geodata, other.Geodata) {
		return false
	}
	return true
}

// NormalizeOutboundSettings converts legacy outbound settings (vnext for vmess/vless
// and servers for trojan/shadowsocks/socks/http) into the flat Xray outbound settings format.
// Only keys not already present in settings are set. Returns true if settings was modified.
func NormalizeOutboundSettings(protocol string, settings map[string]any) bool {
	if settings == nil {
		return false
	}
	switch protocol {
	case "vmess", "vless":
		vnextRaw, ok := settings["vnext"]
		if !ok {
			return false
		}
		vnext, ok := vnextRaw.([]any)
		if !ok || len(vnext) == 0 {
			return false
		}
		first, ok := vnext[0].(map[string]any)
		if !ok {
			return false
		}
		for _, k := range []string{"address", "port", "level", "email"} {
			if v, ok := first[k]; ok {
				if _, exists := settings[k]; !exists {
					settings[k] = v
				}
			}
		}
		if usersRaw, ok := first["users"]; ok {
			if users, ok := usersRaw.([]any); ok && len(users) > 0 {
				if u, ok := users[0].(map[string]any); ok {
					for k, v := range u {
						if _, exists := settings[k]; !exists {
							settings[k] = v
						}
					}
				}
			}
		}
		delete(settings, "vnext")
		return true
	case "trojan", "shadowsocks", "socks", "http":
		serversRaw, ok := settings["servers"]
		if !ok {
			return false
		}
		servers, ok := serversRaw.([]any)
		if !ok || len(servers) == 0 {
			return false
		}
		first, ok := servers[0].(map[string]any)
		if !ok {
			return false
		}
		for k, v := range first {
			if k == "users" {
				continue
			}
			if _, exists := settings[k]; !exists {
				settings[k] = v
			}
		}
		if protocol == "socks" || protocol == "http" {
			if usersRaw, ok := first["users"]; ok {
				if users, ok := usersRaw.([]any); ok && len(users) > 0 {
					if u, ok := users[0].(map[string]any); ok {
						for _, k := range []string{"user", "pass", "level", "email"} {
							if v, ok := u[k]; ok {
								if _, exists := settings[k]; !exists {
									settings[k] = v
								}
							}
						}
					}
				}
			}
		}
		delete(settings, "servers")
		return true
	}
	return false
}

// NormalizeOutboundsJSON normalizes legacy outbound settings in a JSON array of outbounds.
// Returns the re-marshaled indented JSON if at least one outbound changed; otherwise returns raw unchanged.
func NormalizeOutboundsJSON(raw json_util.RawMessage) json_util.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var outbounds []any
	if err := json.Unmarshal(raw, &outbounds); err != nil {
		return raw
	}
	changed := false
	for _, item := range outbounds {
		ob, ok := item.(map[string]any)
		if !ok {
			continue
		}
		protocol, _ := ob["protocol"].(string)
		settings, ok := ob["settings"].(map[string]any)
		if !ok {
			continue
		}
		if NormalizeOutboundSettings(protocol, settings) {
			changed = true
		}
	}
	if !changed {
		return raw
	}
	normalized, err := json.MarshalIndent(outbounds, "", "  ")
	if err != nil {
		return raw
	}
	return json_util.RawMessage(normalized)
}
