package xray

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const maxLuaInlineBytes = 16 * 1024

var (
	luaScriptNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}\.lua$`)
	domainLabelRe   = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	intervalRangeRe = regexp.MustCompile(`^\d+(?:-\d+)?$`)
	forbiddenLuaRe  = regexp.MustCompile(`(?i)\b(os\.execute|io\.popen|package\.loadlib|loadfile|dofile)\b`)
)

// UDPHopConfig configures UDP port hopping inside finalmask.quicParams.udpHop.
type UDPHopConfig struct {
	Ports    string `json:"ports"`
	Interval string `json:"interval,omitempty"`
}

// XDNSConfig configures an xDNS UDP finalmask entry.
type XDNSConfig struct {
	Domains  []string `json:"domains"`
	Resolver string   `json:"resolver,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Label    string   `json:"label,omitempty"`
}

// XICMPConfig configures an xICMP UDP finalmask entry.
type XICMPConfig struct {
	ID          int    `json:"id,omitempty"`
	IntervalMs  int    `json:"intervalMs,omitempty"`
	PayloadSize int    `json:"payloadSize,omitempty"`
	Mode        string `json:"mode,omitempty"`
}

// LuaScriptSpec references a validated Lua obfuscation script or safe inline snippet.
type LuaScriptSpec struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name,omitempty"`
	Inline  string `json:"inline,omitempty"`
}

// FinalMaskConfig describes optional finalmask rules (udphop, xDNS, xICMP, Lua).
type FinalMaskConfig struct {
	UDPHop *UDPHopConfig  `json:"udpHop,omitempty"`
	XDNS   *XDNSConfig    `json:"xdns,omitempty"`
	XICMP  *XICMPConfig   `json:"xicmp,omitempty"`
	Lua    *LuaScriptSpec `json:"lua,omitempty"`
}

// ValidateUDPHopPorts validates comma-separated UDP ports or port ranges (1-65535).
func ValidateUDPHopPorts(ports string) error {
	ports = strings.TrimSpace(ports)
	if ports == "" {
		return errors.New("udphop ports cannot be empty")
	}
	for _, part := range strings.Split(ports, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return errors.New("udphop ports contains empty segment")
		}
		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return fmt.Errorf("invalid udphop port range %q", part)
		}
		start, err := strconv.Atoi(strings.TrimSpace(bounds[0]))
		if err != nil || start < 1 || start > 65535 {
			return fmt.Errorf("invalid udphop port %q", part)
		}
		if len(bounds) == 2 {
			end, err := strconv.Atoi(strings.TrimSpace(bounds[1]))
			if err != nil || end < 1 || end > 65535 || start > end {
				return fmt.Errorf("invalid udphop port range %q", part)
			}
		}
	}
	return nil
}

// ValidateLuaScriptSpec validates Lua script names and inline snippets against
// path traversal and dangerous runtime primitives.
func ValidateLuaScriptSpec(spec *LuaScriptSpec) error {
	if spec == nil || !spec.Enabled {
		return nil
	}
	name := strings.TrimSpace(spec.Name)
	inline := spec.Inline
	if name == "" && strings.TrimSpace(inline) == "" {
		return errors.New("lua script requires a name or inline snippet when enabled")
	}
	if name != "" {
		if strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
			return fmt.Errorf("invalid lua script name %q", name)
		}
		if !luaScriptNameRe.MatchString(name) {
			return fmt.Errorf("lua script name %q must match ^[A-Za-z0-9._-]{1,64}\\.lua$", name)
		}
	}
	if len(inline) > maxLuaInlineBytes {
		return fmt.Errorf("inline lua script exceeds %d bytes", maxLuaInlineBytes)
	}
	if strings.ContainsRune(inline, 0) {
		return errors.New("inline lua script contains null byte")
	}
	if forbiddenLuaRe.MatchString(inline) {
		return errors.New("inline lua script uses forbidden runtime primitive")
	}
	return nil
}

// BuildFinalMaskMap validates cfg and returns a streamSettings.finalmask map.
// Returns nil, nil when cfg has no active features (backward-compatible default).
func BuildFinalMaskMap(cfg FinalMaskConfig) (map[string]any, error) {
	var udpMasks []any
	var quicParams map[string]any

	if cfg.UDPHop != nil && strings.TrimSpace(cfg.UDPHop.Ports) != "" {
		if err := ValidateUDPHopPorts(cfg.UDPHop.Ports); err != nil {
			return nil, err
		}
		hop := map[string]any{
			"ports": strings.TrimSpace(cfg.UDPHop.Ports),
		}
		if interval := strings.TrimSpace(cfg.UDPHop.Interval); interval != "" {
			if !intervalRangeRe.MatchString(interval) {
				return nil, fmt.Errorf("invalid udphop interval %q", interval)
			}
			hop["interval"] = interval
		}
		quicParams = map[string]any{"udpHop": hop}
	}

	if cfg.XDNS != nil && len(cfg.XDNS.Domains) > 0 {
		domains := make([]string, 0, len(cfg.XDNS.Domains))
		for _, d := range cfg.XDNS.Domains {
			d = strings.TrimSpace(d)
			if !domainLabelRe.MatchString(d) {
				return nil, fmt.Errorf("invalid xdns domain %q", d)
			}
			domains = append(domains, d)
		}
		settings := map[string]any{"domains": domains}
		if r := strings.TrimSpace(cfg.XDNS.Resolver); r != "" {
			settings["resolver"] = r
		}
		if m := strings.TrimSpace(cfg.XDNS.Mode); m != "" {
			settings["mode"] = m
		}
		if l := strings.TrimSpace(cfg.XDNS.Label); l != "" {
			settings["label"] = l
		}
		udpMasks = append(udpMasks, map[string]any{
			"type":     "xdns",
			"settings": settings,
		})
	}

	if cfg.XICMP != nil {
		if cfg.XICMP.ID < 0 || cfg.XICMP.ID > 65535 {
			return nil, fmt.Errorf("invalid xicmp id %d", cfg.XICMP.ID)
		}
		if cfg.XICMP.IntervalMs < 0 || cfg.XICMP.IntervalMs > 60000 {
			return nil, fmt.Errorf("invalid xicmp intervalMs %d", cfg.XICMP.IntervalMs)
		}
		if cfg.XICMP.PayloadSize < 0 || cfg.XICMP.PayloadSize > 1400 {
			return nil, fmt.Errorf("invalid xicmp payloadSize %d", cfg.XICMP.PayloadSize)
		}
		settings := map[string]any{}
		if cfg.XICMP.ID > 0 {
			settings["id"] = cfg.XICMP.ID
		}
		if cfg.XICMP.IntervalMs > 0 {
			settings["intervalMs"] = cfg.XICMP.IntervalMs
		}
		if cfg.XICMP.PayloadSize > 0 {
			settings["payloadSize"] = cfg.XICMP.PayloadSize
		}
		if m := strings.TrimSpace(cfg.XICMP.Mode); m != "" {
			settings["mode"] = m
		}
		udpMasks = append(udpMasks, map[string]any{
			"type":     "xicmp",
			"settings": settings,
		})
	}

	if cfg.Lua != nil && cfg.Lua.Enabled {
		if err := ValidateLuaScriptSpec(cfg.Lua); err != nil {
			return nil, err
		}
		settings := map[string]any{}
		if name := strings.TrimSpace(cfg.Lua.Name); name != "" {
			settings["name"] = name
		}
		if strings.TrimSpace(cfg.Lua.Inline) != "" {
			settings["inline"] = cfg.Lua.Inline
		}
		udpMasks = append(udpMasks, map[string]any{
			"type":     "lua",
			"settings": settings,
		})
	}

	if len(udpMasks) == 0 && len(quicParams) == 0 {
		return nil, nil
	}
	out := make(map[string]any, 2)
	if len(udpMasks) > 0 {
		out["udp"] = udpMasks
	}
	if len(quicParams) > 0 {
		out["quicParams"] = quicParams
	}
	return out, nil
}

// BuildFinalMaskJSON validates cfg and serializes it as JSON (empty string when omitted).
func BuildFinalMaskJSON(cfg FinalMaskConfig) (string, error) {
	m, err := BuildFinalMaskMap(cfg)
	if err != nil || m == nil {
		return "", err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
