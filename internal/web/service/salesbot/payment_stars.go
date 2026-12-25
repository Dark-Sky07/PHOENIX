package salesbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

const StarsCurrency = "XTR"

// StarsInvoicePayload defines a Telegram Stars (XTR) invoice payload.
type StarsInvoicePayload struct {
	Title         string `json:"title"`
	Description   string `json:"description"`
	Payload       string `json:"payload"`
	ProviderToken string `json:"provider_token"`
	Currency      string `json:"currency"`
	Amount        int64  `json:"amount"`
}

// StarsPreCheckoutQuery models the fields checked during Telegram pre_checkout_query.
type StarsPreCheckoutQuery struct {
	ID             string `json:"id"`
	Currency       string `json:"currency"`
	TotalAmount    int64  `json:"total_amount"`
	InvoicePayload string `json:"invoice_payload"`
}

// StarsSuccessfulPayment models the fields verified on Telegram successful_payment.
type StarsSuccessfulPayment struct {
	Currency                string `json:"currency"`
	TotalAmount             int64  `json:"total_amount"`
	InvoicePayload          string `json:"invoice_payload"`
	TelegramPaymentChargeID string `json:"telegram_payment_charge_id"`
}

// StarsProvider implements PaymentProvider for Telegram Stars (XTR).
type StarsProvider struct {
	Enabled bool
}

func NewStarsProvider(enabled bool) *StarsProvider {
	return &StarsProvider{Enabled: enabled}
}

func (p *StarsProvider) ProviderName() string { return "telegram_stars" }

func (p *StarsProvider) CreateInvoice(_ context.Context, order model.SalesOrder) (*PaymentInvoice, error) {
	if p == nil || !p.Enabled {
		return nil, ErrPaymentDisabled
	}
	if order.Amount <= 0 {
		return nil, ErrInvalidAmount
	}
	payload := fmt.Sprintf("order:%d:tenant:%d", order.Id, order.ResellerID)
	return &PaymentInvoice{
		Provider:   p.ProviderName(),
		InvoiceID:  payload,
		PaymentURL: "",
		Amount:     order.Amount,
	}, nil
}

// BuildStarsInvoice builds a Telegram Bot API sendInvoice payload for Stars (XTR).
func BuildStarsInvoice(order model.SalesOrder, title string, description string) (*StarsInvoicePayload, error) {
	if order.Amount <= 0 {
		return nil, ErrInvalidAmount
	}
	return &StarsInvoicePayload{
		Title:         strings.TrimSpace(title),
		Description:   strings.TrimSpace(description),
		Payload:       fmt.Sprintf("order:%d:tenant:%d", order.Id, order.ResellerID),
		ProviderToken: "",
		Currency:      StarsCurrency,
		Amount:        order.Amount,
	}, nil
}

// ParseStarsOrderID extracts the order ID from a Stars invoice payload string.
func ParseStarsOrderID(payload string) (int, error) {
	parts := strings.Split(strings.TrimSpace(payload), ":")
	if len(parts) < 2 || parts[0] != "order" {
		return 0, errors.New("invalid stars invoice payload")
	}
	id, err := strconv.Atoi(parts[1])
	if err != nil || id <= 0 {
		return 0, errors.New("invalid stars order id")
	}
	return id, nil
}

// VerifyStarsPreCheckout validates currency and amount on a Telegram pre_checkout_query.
func VerifyStarsPreCheckout(q StarsPreCheckoutQuery, expectedAmount int64) error {
	if q.Currency != StarsCurrency {
		return errors.New("invalid stars currency")
	}
	if expectedAmount <= 0 || q.TotalAmount != expectedAmount {
		return ErrInvalidAmount
	}
	_, err := ParseStarsOrderID(q.InvoicePayload)
	return err
}

// VerifyStarsSuccessfulPayment converts a verified Telegram successful_payment into a WebhookEvent.
func VerifyStarsSuccessfulPayment(sp StarsSuccessfulPayment, expectedAmount int64) (*WebhookEvent, error) {
	if sp.Currency != StarsCurrency {
		return nil, errors.New("invalid stars currency")
	}
	if expectedAmount <= 0 || sp.TotalAmount != expectedAmount {
		return nil, ErrInvalidAmount
	}
	if strings.TrimSpace(sp.TelegramPaymentChargeID) == "" {
		return nil, errors.New("missing telegram_payment_charge_id")
	}
	orderID, err := ParseStarsOrderID(sp.InvoicePayload)
	if err != nil {
		return nil, err
	}
	return &WebhookEvent{
		Provider: "telegram_stars",
		EventID:  sp.TelegramPaymentChargeID,
		OrderID:  orderID,
		Paid:     true,
	}, nil
}

func (p *StarsProvider) VerifyWebhook(payload []byte, signature string, secret string) (*WebhookEvent, error) {
	if !VerifyHMACSignature(payload, signature, secret) {
		return nil, ErrInvalidSignature
	}
	var sp StarsSuccessfulPayment
	if err := json.Unmarshal(payload, &sp); err != nil {
		return nil, err
	}
	return VerifyStarsSuccessfulPayment(sp, sp.TotalAmount)
}
