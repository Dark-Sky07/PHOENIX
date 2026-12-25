package salesbot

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

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

const (
	defaultBaleSalesHost    = "tapi.bale.ai"
	defaultBaleSalesTimeout = 10 * time.Second
	maxBaleSalesRespBytes   = 64 * 1024
)

// BaleSalesAdapter mirrors the reseller sales bot onto Bale Bot API (tapi.bale.ai)
// and delegates all business logic directly to SalesBotService.
type BaleSalesAdapter struct {
	svc        *SalesBotService
	resellerID int
	botToken   string
	baseURL    string
	client     *http.Client
}

// NewBaleSalesAdapter constructs a tenant-scoped Bale sales bot adapter.
func NewBaleSalesAdapter(svc *SalesBotService, resellerID int, botToken string, baseURL string) *BaleSalesAdapter {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		trimmed = "https" + "://" + defaultBaleSalesHost
	}
	return &BaleSalesAdapter{
		svc:        svc,
		resellerID: resellerID,
		botToken:   strings.TrimSpace(botToken),
		baseURL:    trimmed,
		client:     &http.Client{Timeout: defaultBaleSalesTimeout},
	}
}

func validateBaleSalesURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return errors.New("invalid bale base URL")
	}
	if parsed.Scheme == "https" {
		return nil
	}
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

// SendMessage sends a text message via Bale Bot API while redacting the bot token from errors.
func (a *BaleSalesAdapter) SendMessage(ctx context.Context, chatID int64, text string) error {
	if a == nil || a.botToken == "" || chatID == 0 {
		return nil
	}
	msg := strings.TrimSpace(text)
	if msg == "" {
		return errors.New("bale message cannot be empty")
	}
	if err := validateBaleSalesURL(a.baseURL); err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", a.baseURL, a.botToken)
	body, err := json.Marshal(map[string]any{
		"chat_id": chatID,
		"text":    msg,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New(RedactBotToken(err.Error(), a.botToken))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New(RedactBotToken(err.Error(), a.botToken))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBaleSalesRespBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("bale API returned HTTP %d", resp.StatusCode)
	}
	var apiResp struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(raw, &apiResp); err != nil {
		return errors.New("bale API returned invalid JSON")
	}
	if !apiResp.OK {
		desc := RedactBotToken(apiResp.Description, a.botToken)
		if desc == "" {
			desc = "unknown error"
		}
		return fmt.Errorf("bale API error: %s", desc)
	}
	return nil
}

// ListPlans delegates directly to the shared SalesBotService.
func (a *BaleSalesAdapter) ListPlans(enabledOnly bool) ([]model.SalesPlan, error) {
	return a.svc.ListPlans(a.resellerID, enabledOnly)
}

// CreateOrder delegates directly to the shared SalesBotService.
func (a *BaleSalesAdapter) CreateOrder(customerID int, planID int, orderType string, amount int64, note string) (*model.SalesOrder, error) {
	return a.svc.CreateOrder(a.resellerID, customerID, planID, orderType, amount, note)
}

// ClaimFreeTrial delegates directly to the shared SalesBotService.
func (a *BaleSalesAdapter) ClaimFreeTrial(userID int64, username string) (*model.SalesOrder, *model.SalesCustomer, error) {
	return a.svc.ClaimFreeTrial(a.resellerID, userID, username)
}
