package salesbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

const (
	defaultZarinpalHost        = "payment.zarinpal.com"
	defaultZarinpalSandboxHost = "sandbox.zarinpal.com"
	defaultPaymentHTTPTimeout  = 10 * time.Second
	maxPaymentRespBytes        = 64 * 1024
)

// ZarinpalConfig configures the opt-in Zarinpal v4 payment provider.
// Leaving MerchantID empty disables the provider cleanly.
type ZarinpalConfig struct {
	MerchantID  string
	CallbackURL string
	Sandbox     bool
	BaseURL     string
	Timeout     time.Duration
}

// ZarinpalProvider implements PaymentProvider for Zarinpal v4 REST APIs.
type ZarinpalProvider struct {
	cfg    ZarinpalConfig
	client *http.Client
}

// NewZarinpalProvider constructs a Zarinpal v4 provider with safe defaults.
func NewZarinpalProvider(cfg ZarinpalConfig) *ZarinpalProvider {
	cfg.MerchantID = strings.TrimSpace(cfg.MerchantID)
	cfg.CallbackURL = strings.TrimSpace(cfg.CallbackURL)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		if cfg.Sandbox {
			cfg.BaseURL = "https" + "://" + defaultZarinpalSandboxHost
		} else {
			cfg.BaseURL = "https" + "://" + defaultZarinpalHost
		}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultPaymentHTTPTimeout
	}
	return &ZarinpalProvider{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
	}
}

func (p *ZarinpalProvider) ProviderName() string { return "zarinpal" }

func (p *ZarinpalProvider) IsConfigured() bool {
	return p != nil && p.cfg.MerchantID != "" && p.cfg.CallbackURL != ""
}

func (p *ZarinpalProvider) CreateInvoice(ctx context.Context, order model.SalesOrder) (*PaymentInvoice, error) {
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
		"merchant_id":  p.cfg.MerchantID,
		"amount":       order.Amount,
		"callback_url": p.cfg.CallbackURL,
		"description":  fmt.Sprintf("Order #%d", order.Id),
		"metadata":     map[string]string{"order_id": fmt.Sprintf("%d", order.Id)},
	})
	if err != nil {
		return nil, err
	}
	endpoint := p.cfg.BaseURL + "/pg/v4/payment/request.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, errors.New(RedactBotToken(err.Error(), p.cfg.MerchantID))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, errors.New(RedactBotToken(err.Error(), p.cfg.MerchantID))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxPaymentRespBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("zarinpal request returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			Code      int    `json:"code"`
			Authority string `json:"authority"`
			Message   string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, errors.New("zarinpal returned invalid JSON")
	}
	if parsed.Data.Code != 100 || parsed.Data.Authority == "" {
		return nil, fmt.Errorf("zarinpal error code %d: %s", parsed.Data.Code, RedactBotToken(parsed.Data.Message, p.cfg.MerchantID))
	}
	return &PaymentInvoice{
		Provider:   p.ProviderName(),
		InvoiceID:  parsed.Data.Authority,
		PaymentURL: p.cfg.BaseURL + "/pg/StartPay/" + parsed.Data.Authority,
		Amount:     order.Amount,
	}, nil
}

// VerifyAuthority verifies a Zarinpal v4 payment authority against expected amount.
func (p *ZarinpalProvider) VerifyAuthority(ctx context.Context, authority string, amount int64) (int64, error) {
	if !p.IsConfigured() {
		return 0, ErrPaymentDisabled
	}
	authority = strings.TrimSpace(authority)
	if authority == "" || amount <= 0 {
		return 0, ErrInvalidAmount
	}
	if err := validateBaleSalesURL(p.cfg.BaseURL); err != nil {
		return 0, err
	}
	reqBody, err := json.Marshal(map[string]any{
		"merchant_id": p.cfg.MerchantID,
		"amount":      amount,
		"authority":   authority,
	})
	if err != nil {
		return 0, err
	}
	endpoint := p.cfg.BaseURL + "/pg/v4/payment/verify.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return 0, errors.New(RedactBotToken(err.Error(), p.cfg.MerchantID))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, errors.New(RedactBotToken(err.Error(), p.cfg.MerchantID))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxPaymentRespBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("zarinpal verify returned HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			Code  int   `json:"code"`
			RefID int64 `json:"ref_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, errors.New("zarinpal verify returned invalid JSON")
	}
	if parsed.Data.Code != 100 && parsed.Data.Code != 101 {
		return 0, fmt.Errorf("zarinpal verify rejected with code %d", parsed.Data.Code)
	}
	return parsed.Data.RefID, nil
}

// VerifyWebhook verifies a signed Zarinpal webhook JSON payload.
func (p *ZarinpalProvider) VerifyWebhook(payload []byte, signature string, secret string) (*WebhookEvent, error) {
	if !VerifyHMACSignature(payload, signature, secret) {
		return nil, ErrInvalidSignature
	}
	var body struct {
		Authority string `json:"authority"`
		OrderID   int    `json:"orderId"`
		Paid      bool   `json:"paid"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return nil, err
	}
	return &WebhookEvent{
		Provider: p.ProviderName(),
		EventID:  body.Authority,
		OrderID:  body.OrderID,
		Paid:     body.Paid,
	}, nil
}
