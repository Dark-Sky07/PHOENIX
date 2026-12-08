package tgbot

import (
	"bytes"
	"strings"
	"testing"
)

func TestTelegramCodeEscapesUntrustedHTML(t *testing.T) {
	got := telegramCode(`<b>not markup</b> & value`)
	if got != "<code>&lt;b&gt;not markup&lt;/b&gt; &amp; value</code>" {
		t.Fatalf("telegramCode = %q", got)
	}
}

func TestReadBoundedSubscriptionResponse(t *testing.T) {
	payload := []byte("subscription")
	got, err := readBoundedSubscriptionResponse(bytes.NewReader(payload))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("read bounded response = %q, %v", got, err)
	}
	if _, err := readBoundedSubscriptionResponse(bytes.NewReader(bytes.Repeat([]byte("x"), maxTelegramSubscriptionResponseBytes+1))); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized subscription response error = %v", err)
	}
}
