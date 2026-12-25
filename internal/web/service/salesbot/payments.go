package salesbot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

// PaymentInvoice represents a provider-agnostic invoice created for an order.
type PaymentInvoice struct {
	Provider   string `json:"provider"`
	InvoiceID  string `json:"invoiceId"`
	PaymentURL string `json:"paymentUrl"`
	Amount     int64  `json:"amount"`
}

// WebhookEvent represents a verified payment webhook notification.
type WebhookEvent struct {
	Provider string `json:"provider"`
	EventID  string `json:"eventId"`
	OrderID  int    `json:"orderId"`
	Paid     bool   `json:"paid"`
}

// PaymentProvider is a pluggable payment gateway interface (disabled by default).
type PaymentProvider interface {
	ProviderName() string
	CreateInvoice(ctx context.Context, order model.SalesOrder) (*PaymentInvoice, error)
	VerifyWebhook(payload []byte, signature string, secret string) (*WebhookEvent, error)
}

// PaymentStatus reports the tenant's payment gateway configuration state.
type PaymentStatus struct {
	Enabled         bool   `json:"enabled"`
	Provider        string `json:"provider"`
	ProcessedEvents int64  `json:"processedEvents"`
}

// VerifyHMACSignature checks a hex-encoded HMAC-SHA256 signature in constant time.
func VerifyHMACSignature(payload []byte, signature string, secret string) bool {
	sig := strings.TrimPrefix(strings.TrimSpace(signature), "sha256=")
	if sig == "" || secret == "" {
		return false
	}
	expectedBytes, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hmac.Equal(mac.Sum(nil), expectedBytes)
}

// ComputeHMACSignature returns the lowercase hex-encoded HMAC-SHA256 signature.
func ComputeHMACSignature(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *SalesBotService) GetPaymentStatus(resellerID int) (*PaymentStatus, error) {
	cfg, err := s.GetConfig(resellerID)
	if err != nil {
		return nil, err
	}
	var count int64
	if err := database.GetDB().Model(&model.PaymentWebhookEvent{}).Where("reseller_id = ?", resellerID).Count(&count).Error; err != nil {
		return nil, err
	}
	return &PaymentStatus{
		Enabled:         cfg.PaymentEnabled,
		Provider:        cfg.PaymentProvider,
		ProcessedEvents: count,
	}, nil
}

// SettlePaymentWebhook records the webhook event idempotently and approves the
// linked order in a single transaction. Duplicate (provider, event_id) deliveries
// return ErrDuplicateWebhook without double-approving or double-crediting.
func (s *SalesBotService) SettlePaymentWebhook(resellerID int, event WebhookEvent) (*model.SalesOrder, error) {
	provider := strings.TrimSpace(event.Provider)
	eventID := strings.TrimSpace(event.EventID)
	if provider == "" || eventID == "" || event.OrderID <= 0 {
		return nil, ErrInvalidAmount
	}
	var order *model.SalesOrder
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var existing model.PaymentWebhookEvent
		if qErr := tx.Where("provider = ? AND event_id = ?", provider, eventID).First(&existing).Error; qErr == nil {
			return ErrDuplicateWebhook
		} else if !errors.Is(qErr, gorm.ErrRecordNotFound) {
			return qErr
		}
		rec := model.PaymentWebhookEvent{
			ResellerID: resellerID,
			Provider:   provider,
			EventID:    eventID,
			OrderID:    event.OrderID,
			Status:     "processed",
		}
		if err := tx.Create(&rec).Error; err != nil {
			return err
		}
		if !event.Paid {
			return nil
		}
		approved, err := approveOrderTx(tx, resellerID, event.OrderID, "settled via "+provider)
		if err != nil {
			return err
		}
		order = approved
		return nil
	})
	return order, err
}
