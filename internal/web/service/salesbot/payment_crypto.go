package salesbot

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

const defaultCryptoAPIHost = "api.nowpayments.io"

// CryptoConfig configures the opt-in NOWPayments / generic crypto payment provider.
// Leaving APIKey empty disables the provider cleanly.
type CryptoConfig struct {
	APIKey        string
	IPNSecret     string
	PriceCurrency string
	BaseURL       string
	CallbackURL   string
	Timeout       time.Duration
}

// CryptoProvider implements PaymentProvider for NOWPayments / generic crypto webhooks.
type CryptoProvider struct {
	cfg    CryptoConfig
	client *http.Client
}

// NewCryptoProvider constructs a crypto payment provider with safe defaults.
func NewCryptoProvider(cfg CryptoConfig) *CryptoProvider {
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.IPNSecret = strings.TrimSpace(cfg.IPNSecret)
	cfg.PriceCurrency = strings.ToLower(strings.TrimSpace(cfg.PriceCurrency))
	if cfg.PriceCurrency == "" {
		cfg.PriceCurrency = "usd"
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https" + "://" + defaultCryptoAPIHost
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultPaymentHTTPTimeout
	}
	return &CryptoProvider{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
	}
}

func (p *CryptoProvider) ProviderName() string { return "crypto" }

func (p *CryptoProvider) IsConfigured() bool {
	return p != nil && p.cfg.APIKey != ""
}

// VerifyHMACSHA512 verifies a hex-encoded HMAC-SHA512 signature in constant time.
func VerifyHMACSHA512(payload []byte, signature string, secret string) bool {
	sig := strings.TrimPrefix(strings.TrimSpace(signature), "sha512=")
	if sig == "" || secret == "" {
		return false
	}
	expectedBytes, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(payload)
	return hmac.Equal(mac.Sum(nil), expectedBytes)
}

// ComputeHMACSHA512 returns the lowercase hex-encoded HMAC-SHA512 signature.
func ComputeHMACSHA512(payload []byte, secret string) string {
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *CryptoProvider) CreateInvoice(ctx context.Context, order model.SalesOrder) (*PaymentInvoice, error) {
	if !p.IsConfigured() {
		return nil, ErrPaymentDisabled
	}
	if order.Amount <= 0 {
		return nil, ErrInvalidAmount
	}
	if err := validateBaleSalesURL(p.cfg.BaseURL); err != nil {
		return nil, err
	}
	reqBody, err := json.Marshal(map[string]any{
		"price_amount":      order.Amount,
		"price_currency":    p.cfg.PriceCurrency,
		"order_id":          fmt.Sprintf("%d", order.Id),
		"order_description": fmt.Sprintf("Order #%d", order.Id),
		"ipn_callback_url":  p.cfg.CallbackURL,
	})
	if err != nil {
		return nil, err
	}
	endpoint := p.cfg.BaseURL + "/v1/invoice"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, errors.New(RedactBotToken(err.Error(), p.cfg.APIKey))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.cfg.APIKey)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, errors.New(RedactBotToken(err.Error(), p.cfg.APIKey))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxPaymentRespBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("crypto invoice returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		ID         string `json:"id"`
		InvoiceURL string `json:"invoice_url"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.ID == "" {
		return nil, errors.New("crypto provider returned invalid invoice JSON")
	}
	return &PaymentInvoice{
		Provider:   p.ProviderName(),
		InvoiceID:  parsed.ID,
		PaymentURL: parsed.InvoiceURL,
		Amount:     order.Amount,
	}, nil
}

// VerifyWebhook accepts either HMAC-SHA512 (NOWPayments standard) or HMAC-SHA256 signatures.
func (p *CryptoProvider) VerifyWebhook(payload []byte, signature string, secret string) (*WebhookEvent, error) {
	if !VerifyHMACSHA512(payload, signature, secret) && !VerifyHMACSignature(payload, signature, secret) {
		return nil, ErrInvalidSignature
	}
	var body struct {
		PaymentID     any    `json:"payment_id"`
		OrderID       int    `json:"order_id"`
		PaymentStatus string `json:"payment_status"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(body.PaymentStatus))
	paid := status == "finished" || status == "confirmed"
	return &WebhookEvent{
		Provider: p.ProviderName(),
		EventID:  fmt.Sprintf("%v", body.PaymentID),
		OrderID:  body.OrderID,
		Paid:     paid,
	}, nil
}
