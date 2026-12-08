package runtime

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestRemoteDoBoundsDefaultResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"obj":"` + strings.Repeat("x", int(remoteMaxResponseBytes)) + `"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	remote := NewRemote(&model.Node{Address: net.ParseIP(parsed.Hostname()).String(), Port: port, Scheme: "http", ApiToken: "test", AllowPrivateAddress: true})
	if _, err := remote.do(context.Background(), http.MethodGet, "/large", nil); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("remote oversized response error = %v, want limit error", err)
	}
}
