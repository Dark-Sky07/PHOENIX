package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultBaleHost    = "tapi.bale.ai"
	defaultBaleTimeout = 10 * time.Second
	maxBaleRespBytes   = 64 * 1024
)

// BaleConfig holds optional Bale Bot API settings. Leaving BotToken or ChatID
// empty disables Bale notifications cleanly (backward-compatible default).
type BaleConfig struct {
	BotToken string
	ChatID   string
	BaseURL  string
	Timeout  time.Duration
}

// BaleClient sends optional alert messages via the Bale Bot API.
type BaleClient struct {
	cfg    BaleConfig
	client *http.Client
}

// NewBaleClient constructs a BaleClient with safe defaults and endpoint validation.
func NewBaleClient(cfg BaleConfig) *BaleClient {
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	cfg.ChatID = strings.TrimSpace(cfg.ChatID)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https" + "://" + defaultBaleHost
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultBaleTimeout
	}
	return &BaleClient{
		cfg: cfg,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

// IsConfigured reports whether both BotToken and ChatID are set.
func (c *BaleClient) IsConfigured() bool {
	return c != nil && c.cfg.BotToken != "" && c.cfg.ChatID != ""
}

func validateBaleBaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return errors.New("invalid bale base URL")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	// Allow plain HTTP only for loopback test servers.
	if parsed.Scheme == "http" {
		host := parsed.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("bale base URL must use HTTPS")
}

func redactBaleToken(msg string, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "[REDACTED]")
}

// SendMessage posts a text notification to Bale when configured.
// Returns nil without sending if BotToken or ChatID is empty.
func (c *BaleClient) SendMessage(ctx context.Context, text string) error {
	if !c.IsConfigured() {
		return nil
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("bale message text cannot be empty")
	}
	if err := validateBaleBaseURL(c.cfg.BaseURL); err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", c.cfg.BaseURL, c.cfg.BotToken)
	payload, err := json.Marshal(map[string]string{
		"chat_id": c.cfg.ChatID,
		"text":    text,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New(redactBaleToken(err.Error(), c.cfg.BotToken))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return errors.New(redactBaleToken(err.Error(), c.cfg.BotToken))
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBaleRespBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("bale API returned HTTP %d", resp.StatusCode)
	}
	var apiResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return errors.New("bale API returned invalid JSON")
	}
	if !apiResp.OK {
		desc := redactBaleToken(apiResp.Description, c.cfg.BotToken)
		if desc == "" {
			desc = "unknown error"
		}
		return fmt.Errorf("bale API error: %s", desc)
	}
	return nil
}
