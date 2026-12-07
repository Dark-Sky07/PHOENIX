// Package nativeprotocol contains the narrow persisted settings contract for
// non-Xray native protocol runtimes.
package nativeprotocol

import (
	"fmt"
	"strings"

	"golang.org/x/net/idna"
)

type CertificateRef struct {
	Source       string `json:"source"`
	DNSProfileID int    `json:"dnsProfileId,omitempty"`
}

// NormalizeCertificateRef accepts only panel material or a positive ID of a
// PHOENIX-managed DNS certificate profile. It deliberately has no raw PEM,
// path, hostname, URI, command or arbitrary sidecar configuration escape hatch.
func NormalizeCertificateRef(ref CertificateRef) (CertificateRef, error) {
	ref.Source = strings.TrimSpace(ref.Source)
	switch ref.Source {
	case "panel":
		if ref.DNSProfileID != 0 {
			return CertificateRef{}, fmt.Errorf("panel certificate selector must not specify a DNS profile")
		}
		return CertificateRef{Source: "panel"}, nil
	case "dns_profile":
		if ref.DNSProfileID <= 0 {
			return CertificateRef{}, fmt.Errorf("DNS certificate selector requires a positive DNS profile ID")
		}
		return CertificateRef{Source: "dns_profile", DNSProfileID: ref.DNSProfileID}, nil
	default:
		return CertificateRef{}, fmt.Errorf("unsupported managed certificate selector")
	}
}

// ConcreteDNSName rejects IPs, wildcards and malformed/non-concrete DNS names
// before a managed certificate name can reach a TLS SNI or generated client
// profile. The returned value is its lowercase IDNA ASCII representation.
func ConcreteDNSName(raw string) (string, error) {
	name := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	if name == "" || strings.Contains(name, "*") || strings.ContainsAny(name, "/\\:@?#") {
		return "", fmt.Errorf("certificate name must be a concrete DNS name")
	}
	ascii, err := idna.Lookup.ToASCII(name)
	if err != nil || ascii == "" || len(ascii) > 253 {
		return "", fmt.Errorf("invalid certificate DNS name")
	}
	for _, label := range strings.Split(ascii, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", fmt.Errorf("invalid certificate DNS name")
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return "", fmt.Errorf("invalid certificate DNS name")
			}
		}
	}
	return strings.ToLower(ascii), nil
}
