package panel

import (
	"fmt"
	"net/url"
	"strings"
)

// normalizeMirrorBase validates an optional HTTPS mirror/proxy prefix and trims
// trailing slashes. Empty or non-HTTPS values are ignored so updates never
// downgrade transport security.
func normalizeMirrorBase(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return ""
	}
	return strings.TrimRight(trimmed, "/")
}

// buildCandidateURLs returns ordered, deduplicated download URLs starting with
// the canonical URL and appending any valid configured HTTPS mirror or proxy
// prefix as fallback.
func buildCandidateURLs(primaryURL, mirrorEnv, proxyEnv string) []string {
	var candidates []string
	seen := make(map[string]struct{}, 3)
	add := func(u string) {
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		candidates = append(candidates, u)
	}

	add(primaryURL)
	if mirror := normalizeMirrorBase(mirrorEnv); mirror != "" {
		add(mirror + "/" + primaryURL)
	}
	if proxy := normalizeMirrorBase(proxyEnv); proxy != "" {
		add(proxy + "/" + primaryURL)
	}
	return candidates
}

// resolveLatestTagFromRedirect extracts a validated release tag from a GitHub
// releases/latest redirect Location header (used when api.github.com is rate-limited
// or unreachable from restricted networks).
func resolveLatestTagFromRedirect(location string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(location, marker)
	if idx < 0 {
		return ""
	}
	tag := location[idx+len(marker):]
	if q := strings.IndexAny(tag, "?#/ "); q >= 0 {
		tag = tag[:q]
	}
	tag = strings.TrimSpace(tag)
	if !panelReleaseTagPattern.MatchString(tag) {
		return ""
	}
	return tag
}

// formatUpdateNetworkError produces an actionable error message for panel
// update network failures, including mirror/proxy configuration hints.
func formatUpdateNetworkError(endpoint string, err error) string {
	return fmt.Sprintf(
		"update request failed for %s: %v (if GitHub is restricted or rate-limited on this server, set PHOENIX_GITHUB_MIRROR or PHOENIX_PROXY_URL to an HTTPS mirror/proxy and retry)",
		endpoint,
		err,
	)
}
