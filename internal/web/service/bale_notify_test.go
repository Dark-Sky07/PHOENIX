package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBaleClientUnconfiguredNoOp(t *testing.T) {
	c := NewBaleClient(BaleConfig{})
	if c.IsConfigured() {
		t.Fatal("expected unconfigured client")
	}
	if err := c.SendMessage(context.Background(), "hello"); err != nil {
		t.Fatalf("expected nil error for unconfigured no-op, got %v", err)
	}
}

func TestBaleClientSendMessageSuccess(t *testing.T) {
	const token = "secret-token-123"
	var gotPath string
	var gotBody map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("failed to decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := NewBaleClient(BaleConfig{
		BotToken: token,
		ChatID:   "987654",
		BaseURL:  srv.URL,
	})
	if err := c.SendMessage(context.Background(), "alert text"); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	wantPath := "/bot" + token + "/sendMessage"
	if gotPath != wantPath {
		t.Errorf("expected path %q, got %q", wantPath, gotPath)
	}
	if gotBody["chat_id"] != "987654" || gotBody["text"] != "alert text" {
		t.Errorf("unexpected payload: %+v", gotBody)
	}
}

func TestBaleClientHTTPErrorRedactsToken(t *testing.T) {
	const token = "super-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("failed for token " + token))
	}))
	defer srv.Close()

	c := NewBaleClient(BaleConfig{
		BotToken: token,
		ChatID:   "123",
		BaseURL:  srv.URL,
	})
	err := c.SendMessage(context.Background(), "ping")
	if err == nil {
		t.Fatal("expected error for HTTP 502")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("expected token to be redacted in error: %v", err)
	}
}

func TestBaleClientAPIError(t *testing.T) {
	const token = "api-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"description":"bad request for ` + token + `"}`))
	}))
	defer srv.Close()

	c := NewBaleClient(BaleConfig{
		BotToken: token,
		ChatID:   "123",
		BaseURL:  srv.URL,
	})
	err := c.SendMessage(context.Background(), "ping")
	if err == nil {
		t.Fatal("expected error for ok:false response")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("expected token to be redacted in API error: %v", err)
	}
}

func TestBaleClientRejectsInsecureBaseURL(t *testing.T) {
	c := NewBaleClient(BaleConfig{
		BotToken: "token",
		ChatID:   "123",
		BaseURL:  "http://example.com",
	})
	if err := c.SendMessage(context.Background(), "ping"); err == nil {
		t.Fatal("expected error for insecure non-loopback http base URL")
	}
}
