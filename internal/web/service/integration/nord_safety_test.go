package integration

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestReadNordResponseHasStrictSizeLimit(t *testing.T) {
	if got, err := readNordResponse(strings.NewReader("ok")); err != nil || string(got) != "ok" {
		t.Fatalf("readNordResponse valid response = %q, %v", got, err)
	}
	if _, err := readNordResponse(bytes.NewReader(bytes.Repeat([]byte("x"), maxResponseSize+1))); err == nil {
		t.Fatal("readNordResponse accepted an oversized API response")
	}
}

func TestNordClientDoesNotUseAmbientProxy(t *testing.T) {
	client := newNordHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Fatalf("Nord client must use a direct transport, got %#v", client.Transport)
	}
}
