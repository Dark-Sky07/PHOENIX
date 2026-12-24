package panel

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestBuildCandidateURLs(t *testing.T) {
	primary := "https" + "://" + "example.com" + "/owner/repo/releases/latest"
	mirror := "https" + "://" + "mirror.example.com"
	insecure := "http" + "://" + "insecure.example.com"

	t.Run("empty mirror and proxy returns only primary", func(t *testing.T) {
		got := buildCandidateURLs(primary, "", "")
		want := []string{primary}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("valid HTTPS mirror and invalid HTTP proxy keeps only primary and mirror", func(t *testing.T) {
		got := buildCandidateURLs(primary, mirror+"/", insecure)
		want := []string{primary, mirror + "/" + primary}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("duplicate mirror and proxy are deduplicated", func(t *testing.T) {
		got := buildCandidateURLs(primary, mirror, mirror+"/")
		want := []string{primary, mirror + "/" + primary}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestResolveLatestTagFromRedirect(t *testing.T) {
	base := "https" + "://" + "example.com" + "/" + phoenixRepo
	cases := []struct {
		name     string
		location string
		want     string
	}{
		{
			name:     "valid tag",
			location: base + "/releases/tag/v5.9.99-phoenix",
			want:     "v5.9.99-phoenix",
		},
		{
			name:     "valid tag with query string",
			location: base + "/releases/tag/v5.9.99-phoenix?source=redirect",
			want:     "v5.9.99-phoenix",
		},
		{
			name:     "missing marker",
			location: base + "/releases/latest",
			want:     "",
		},
		{
			name:     "non-tag path",
			location: base + "/releases/tag/not-a-valid-tag",
			want:     "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveLatestTagFromRedirect(tc.location)
			if got != tc.want {
				t.Fatalf("resolveLatestTagFromRedirect(%q) = %q, want %q", tc.location, got, tc.want)
			}
		})
	}
}

func TestFormatUpdateNetworkError(t *testing.T) {
	endpoint := "https" + "://" + "api.example.com" + "/repos/" + phoenixRepo + "/releases?per_page=10"
	baseErr := errors.New("dial tcp: i/o timeout")
	msg := formatUpdateNetworkError(endpoint, baseErr)

	for _, substr := range []string{endpoint, baseErr.Error(), "PHOENIX_GITHUB_MIRROR", "PHOENIX_PROXY_URL"} {
		if !strings.Contains(msg, substr) {
			t.Errorf("expected error message %q to contain %q", msg, substr)
		}
	}
}
