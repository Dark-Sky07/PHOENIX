package smartdns

import (
	"sort"
	"strings"
	"sync"
)

// MatchResult describes whether a hostname matches the active Smart DNS allowlist.
type MatchResult struct {
	Matched     bool   `json:"matched"`
	Domain      string `json:"domain"`
	MatchedRule string `json:"matchedRule,omitempty"`
	Source      string `json:"source,omitempty"` // "custom" | "uploaded" | "external" | "pack"
	Pack        string `json:"pack,omitempty"`
}

type ruleMeta struct {
	source string
	pack   string
}

// Matcher performs thread-safe exact and suffix/subdomain matching.
type Matcher struct {
	mu    sync.RWMutex
	rules map[string]ruleMeta
}

// NewMatcher builds a Matcher from cfg.
func NewMatcher(cfg *Config) *Matcher {
	m := &Matcher{rules: make(map[string]ruleMeta)}
	if cfg != nil {
		m.Rebuild(cfg)
	}
	return m
}

// Rebuild replaces all active rules atomically from cfg.
func (m *Matcher) Rebuild(cfg *Config) {
	rules := make(map[string]ruleMeta)
	if cfg != nil {
		enabledSet := make(map[string]struct{}, len(cfg.EnabledPacks))
		for _, id := range cfg.EnabledPacks {
			enabledSet[id] = struct{}{}
		}
		for _, pack := range builtinPacks {
			if _, ok := enabledSet[pack.ID]; !ok {
				continue
			}
			for _, raw := range pack.Domains {
				if d := NormalizeDomain(raw); d != "" {
					rules[d] = ruleMeta{source: "pack", pack: pack.ID}
				}
			}
		}
		for _, raw := range cfg.ExternalDomains {
			if d := NormalizeDomain(raw); d != "" {
				rules[d] = ruleMeta{source: "external"}
			}
		}
		for _, raw := range cfg.UploadedDomains {
			if d := NormalizeDomain(raw); d != "" {
				rules[d] = ruleMeta{source: "uploaded"}
			}
		}
		for _, raw := range cfg.CustomDomains {
			if d := NormalizeDomain(raw); d != "" {
				rules[d] = ruleMeta{source: "custom"}
			}
		}
	}
	m.mu.Lock()
	m.rules = rules
	m.mu.Unlock()
}

// ActiveCount returns the total number of unique normalized domain rules.
func (m *Matcher) ActiveCount() int {
	m.mu.RLock()
	n := len(m.rules)
	m.mu.RUnlock()
	return n
}

// TestDomain checks host against exact and parent-domain suffix rules.
func (m *Matcher) TestDomain(host string) MatchResult {
	domain := NormalizeDomain(host)
	if domain == "" {
		return MatchResult{Matched: false, Domain: ""}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	cur := domain
	for {
		if meta, ok := m.rules[cur]; ok {
			return MatchResult{
				Matched:     true,
				Domain:      domain,
				MatchedRule: cur,
				Source:      meta.source,
				Pack:        meta.pack,
			}
		}
		idx := strings.IndexByte(cur, '.')
		if idx < 0 || idx+1 >= len(cur) {
			break
		}
		cur = cur[idx+1:]
	}
	return MatchResult{Matched: false, Domain: domain}
}

// NormalizeDomain trims URLs, wildcards, ports, paths, and trailing dots.
func NormalizeDomain(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, ";") {
		return ""
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	// Strip optional port (avoid stripping IPv6 brackets without port)
	if !strings.HasPrefix(s, "[") {
		if i := strings.LastIndexByte(s, ':'); i >= 0 {
			s = s[:i]
		}
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, "domain:")
	s = strings.TrimPrefix(s, "full:")
	s = strings.Trim(s, ". \t\r\n")
	if s == "" || !strings.Contains(s, ".") {
		return ""
	}
	if strings.ContainsAny(s, " \t\r\n,;*") {
		return ""
	}
	return s
}

// ParseDomainList extracts normalized, deduplicated domains from text/CSV content.
func ParseDomainList(content string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") || strings.HasPrefix(line, ";") {
			continue
		}
		// Strip inline comments
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		// Support comma-separated rows (.csv)
		for _, part := range strings.Split(line, ",") {
			if d := NormalizeDomain(part); d != "" {
				if _, dup := seen[d]; !dup {
					seen[d] = struct{}{}
					out = append(out, d)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// NormalizeDomainSlice normalizes, deduplicates, and sorts a slice of domains.
func NormalizeDomainSlice(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		if d := NormalizeDomain(raw); d != "" {
			if _, dup := seen[d]; !dup {
				seen[d] = struct{}{}
				out = append(out, d)
			}
		}
	}
	sort.Strings(out)
	return out
}
