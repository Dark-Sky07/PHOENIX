package service

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
	"testing"
)

func TestPinnedGeofileAllowlistHasImmutableVerifiedAssets(t *testing.T) {
	if len(pinnedGeofileAllowlist) != 6 {
		t.Fatalf("pinned geofile count = %d, want 6", len(pinnedGeofileAllowlist))
	}
	for name, entry := range pinnedGeofileAllowlist {
		if entry.FileName != name || !strings.HasSuffix(name, ".dat") {
			t.Errorf("invalid geofile mapping %q: %#v", name, entry)
		}
		u, err := url.Parse(entry.URL)
		if err != nil || u.Scheme != "https" || u.Host != "github.com" || strings.Contains(entry.URL, "/latest/") {
			t.Errorf("%s is not a pinned GitHub HTTPS release URL: %q", name, entry.URL)
		}
		digest, err := hex.DecodeString(entry.SHA256)
		if err != nil || len(digest) != sha256.Size {
			t.Errorf("%s has invalid SHA-256 pin %q", name, entry.SHA256)
		}
	}
}
