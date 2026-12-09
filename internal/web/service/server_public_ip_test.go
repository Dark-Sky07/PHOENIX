package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type publicIPTestRoundTripper func(*http.Request) (*http.Response, error)

func (f publicIPTestRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestGetPublicIPValidatesEndpointAndResponse(t *testing.T) {
	// Use a transport selected per test instead of a local HTTP listener: the
	// production client intentionally rejects loopback targets.
	responseClient := func(body string, status int) *http.Client {
		return &http.Client{Transport: publicIPTestRoundTripper(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		})}
	}

	tests := []struct {
		name      string
		endpoint  string
		body      string
		status    int
		nilClient bool
		want      string
	}{
		{name: "canonical IPv4", endpoint: "https://api.ipify.org", body: " 8.8.8.8\n", status: http.StatusOK, want: "8.8.8.8"},
		{name: "canonical IPv6", endpoint: "https://api6.ipify.org", body: "2001:4860:4860::8888", status: http.StatusOK, want: "2001:4860:4860::8888"},
		{name: "reject HTTP endpoint", endpoint: "http://api.ipify.org", body: "8.8.8.8", status: http.StatusOK, want: "N/A"},
		{name: "reject endpoint user info", endpoint: "https://user@api.ipify.org", body: "8.8.8.8", status: http.StatusOK, want: "N/A"},
		{name: "reject private response", endpoint: "https://api.ipify.org", body: "127.0.0.1", status: http.StatusOK, want: "N/A"},
		{name: "reject malformed response", endpoint: "https://api.ipify.org", body: "not-an-ip", status: http.StatusOK, want: "N/A"},
		{name: "reject oversized response", endpoint: "https://api.ipify.org", body: strings.Repeat("1", publicIPResponseMaxBytes+1), status: http.StatusOK, want: "N/A"},
		{name: "reject redirect response", endpoint: "https://api.ipify.org", body: "8.8.8.8", status: http.StatusFound, want: "N/A"},
		{name: "reject nil client", endpoint: "https://api.ipify.org", body: "8.8.8.8", status: http.StatusOK, nilClient: true, want: "N/A"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var client *http.Client
			if !tt.nilClient {
				client = responseClient(tt.body, tt.status)
			}
			if got := getPublicIPWithClient(client, tt.endpoint); got != tt.want {
				t.Fatalf("getPublicIPWithClient() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPublicIPClientUsesGuardedDirectTransport(t *testing.T) {
	client := NewSafePublicHTTPClient(3 * time.Second)
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport type = %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("public IP client must not inherit an ambient proxy")
	}
	if transport.DialContext == nil || transport.MaxResponseHeaderBytes != 64<<10 {
		t.Fatal("public IP client lacks guarded dialing or response-header limit")
	}
	if client.CheckRedirect == nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("public IP client must reject redirects")
	}
}
