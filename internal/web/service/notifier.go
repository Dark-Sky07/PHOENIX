package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/random"
	"gorm.io/gorm"
)

const (
	notificationMaxAttempts       = 6
	notificationVerificationTTL   = 15 * time.Minute
	notificationVerificationLimit = 5
	notificationLease             = 2 * time.Minute
)

var (
	notificationTelegramAddress = regexp.MustCompile(`^-?[0-9]{1,20}$`)
	notificationSMSAddress      = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)
	notificationEvent           = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,95}$`)
)

// NotifierService owns endpoint verification and the durable, at-least-once
// delivery queue. Network delivery happens only in ProcessDue, never in a
// portal request path.
type NotifierService struct{}

type NotificationEndpointView struct {
	ID                    int    `json:"id"`
	Channel               string `json:"channel"`
	Enabled               bool   `json:"enabled"`
	VerifiedAt            int64  `json:"verifiedAt"`
	VerificationExpiresAt int64  `json:"verificationExpiresAt,omitempty"`
	CreatedAt             int64  `json:"createdAt"`
}

type NotificationDeliveryView struct {
	ID          int    `json:"id"`
	EndpointID  int    `json:"endpointId"`
	Channel     string `json:"channel"`
	Event       string `json:"event"`
	Subject     string `json:"subject"`
	Status      string `json:"status"`
	Attempts    int    `json:"attempts"`
	LastError   string `json:"lastError,omitempty"`
	CreatedAt   int64  `json:"createdAt"`
	DeliveredAt int64  `json:"deliveredAt"`
}

func normalizeNotificationChannel(channel string) (string, error) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	switch channel {
	case "email", "telegram", "sms":
		return channel, nil
	default:
		return "", common.NewError("unsupported notification channel")
	}
}

func normalizeNotificationAddress(channel, raw string) (string, error) {
	address := strings.TrimSpace(raw)
	if address == "" || len(address) > 254 || strings.IndexFunc(address, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return "", common.NewError("notification address is invalid")
	}
	switch channel {
	case "email":
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address || len(address) > 254 {
			return "", common.NewError("notification email address is invalid")
		}
		return strings.ToLower(address), nil
	case "telegram":
		if !notificationTelegramAddress.MatchString(address) {
			return "", common.NewError("telegram chat ID is invalid")
		}
	case "sms":
		if !notificationSMSAddress.MatchString(address) {
			return "", common.NewError("SMS address must use E.164 format")
		}
	}
	return address, nil
}

func notificationAddressHash(channel, value string) string {
	sum := sha256.Sum256([]byte("phoenix-notification-address-v1\x00" + channel + "\x00" + value))
	return hex.EncodeToString(sum[:])
}

func notificationVerificationHash(endpointID int, code string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("phoenix-notification-verification-v1\x00%d\x00%s", endpointID, code)))
	return hex.EncodeToString(sum[:])
}

func newNotificationVerificationCode() string { return fmt.Sprintf("%06d", random.Num(1_000_000)) }

// AddEndpoint creates a disabled destination and queues a short-lived proof to
// it. The plaintext destination and proof never appear in the API response.
func (NotifierService) AddEndpoint(accountID int, channel, address string) (*NotificationEndpointView, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	channel, err := normalizeNotificationChannel(channel)
	if err != nil {
		return nil, err
	}
	address, err = normalizeNotificationAddress(channel, address)
	if err != nil {
		return nil, err
	}
	ciphertext, err := encryptPanelSecret("notification-endpoint-v1", address)
	if err != nil {
		return nil, err
	}
	code := newNotificationVerificationCode()
	now := time.Now()
	row := &model.NotificationEndpoint{
		CustomerAccountID:     accountID,
		Channel:               channel,
		AddressEncrypted:      ciphertext,
		AddressHash:           notificationAddressHash(channel, address),
		VerificationExpiresAt: now.Add(notificationVerificationTTL).UnixMilli(),
	}
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return common.NewError("notification destination already exists")
		}
		row.VerificationHash = notificationVerificationHash(row.ID, code)
		if err := tx.Model(row).Update("verification_hash", row.VerificationHash).Error; err != nil {
			return err
		}
		_, err := queueNotificationTx(tx, row, "endpoint.verify", "Verify notification destination", "Your PHOENIX verification code is "+code+". It expires in 15 minutes.", true)
		return err
	}); err != nil {
		return nil, err
	}
	return notificationEndpointView(row), nil
}

func (NotifierService) ListEndpoints(accountID int) ([]NotificationEndpointView, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	var rows []model.NotificationEndpoint
	if err := database.GetDB().Where("customer_account_id = ?", accountID).Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]NotificationEndpointView, 0, len(rows))
	for i := range rows {
		out = append(out, *notificationEndpointView(&rows[i]))
	}
	return out, nil
}

func (NotifierService) VerifyEndpoint(accountID, endpointID int, code string) error {
	if accountID <= 0 || endpointID <= 0 || !regexp.MustCompile(`^[0-9]{6}$`).MatchString(strings.TrimSpace(code)) {
		return common.NewError("notification verification code is invalid")
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var endpoint model.NotificationEndpoint
		if err := tx.Where("id = ? AND customer_account_id = ?", endpointID, accountID).First(&endpoint).Error; err != nil {
			return common.NewError("notification destination is unavailable")
		}
		now := time.Now().UnixMilli()
		if endpoint.VerifiedAt > 0 && endpoint.Enabled {
			return nil
		}
		if endpoint.VerificationHash == "" || endpoint.VerificationExpiresAt < now || endpoint.VerificationAttempts >= notificationVerificationLimit {
			return common.NewError("notification verification expired; add the destination again")
		}
		expected := notificationVerificationHash(endpoint.ID, strings.TrimSpace(code))
		if subtle.ConstantTimeCompare([]byte(endpoint.VerificationHash), []byte(expected)) != 1 {
			if err := tx.Model(&endpoint).Update("verification_attempts", endpoint.VerificationAttempts+1).Error; err != nil {
				return err
			}
			return common.NewError("notification verification code is invalid")
		}
		return tx.Model(&endpoint).Updates(map[string]any{
			"enabled":                 true,
			"verified_at":             now,
			"verification_hash":       "",
			"verification_expires_at": int64(0),
			"verification_attempts":   0,
		}).Error
	})
}

func (NotifierService) DeleteEndpoint(accountID, endpointID int) error {
	if accountID <= 0 || endpointID <= 0 {
		return common.NewError("invalid notification destination")
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("endpoint_id = ?", endpointID).Delete(&model.NotificationDelivery{}).Error; err != nil {
			return err
		}
		result := tx.Where("id = ? AND customer_account_id = ?", endpointID, accountID).Delete(&model.NotificationEndpoint{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return common.NewError("notification destination is unavailable")
		}
		return nil
	})
}

func (NotifierService) ListDeliveries(accountID int, limit int) ([]NotificationDeliveryView, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var rows []NotificationDeliveryView
	err := database.GetDB().Table((model.NotificationDelivery{}).TableName()+" AS d").
		Select("d.id, d.endpoint_id, e.channel, d.event, d.subject, d.status, d.attempts, d.last_error, d.created_at, d.delivered_at").
		Joins("JOIN notification_endpoints AS e ON e.id = d.endpoint_id").
		Where("e.customer_account_id = ?", accountID).Order("d.id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// Queue creates an event only for a verified, enabled destination. It is for
// server-rendered lifecycle messages, not arbitrary portal text.
func (NotifierService) Queue(endpointID int, event, subject, body string) (*model.NotificationDelivery, error) {
	var endpoint model.NotificationEndpoint
	if err := database.GetDB().Where("id = ?", endpointID).First(&endpoint).Error; err != nil {
		return nil, common.NewError("notification destination is unavailable")
	}
	if !endpoint.Enabled || endpoint.VerifiedAt == 0 {
		return nil, common.NewError("verified notification destination is required")
	}
	row, err := queueNotification(&endpoint, event, subject, body, false)
	return row, err
}

// QueueForAccount is used by durable commercial lifecycle transitions. It
// records independent deliveries for every verified destination and never
// places service links or credentials in the message body.
func (NotifierService) QueueForAccount(accountID int, event, subject, body string) {
	if accountID <= 0 {
		return
	}
	_ = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var endpoints []model.NotificationEndpoint
		if err := tx.Where("customer_account_id = ? AND enabled = ? AND verified_at > 0", accountID, true).Find(&endpoints).Error; err != nil {
			return err
		}
		for i := range endpoints {
			if _, err := queueNotificationTx(tx, &endpoints[i], event, subject, body, false); err != nil {
				return err
			}
		}
		return nil
	})
}

func queueNotification(endpoint *model.NotificationEndpoint, event, subject, body string, allowUnverified bool) (*model.NotificationDelivery, error) {
	var row *model.NotificationDelivery
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		created, err := queueNotificationTx(tx, endpoint, event, subject, body, allowUnverified)
		row = created
		return err
	})
	return row, err
}

func queueNotificationTx(tx *gorm.DB, endpoint *model.NotificationEndpoint, event, subject, body string, allowUnverified bool) (*model.NotificationDelivery, error) {
	if endpoint == nil || endpoint.ID <= 0 || (!allowUnverified && (!endpoint.Enabled || endpoint.VerifiedAt == 0)) ||
		!notificationEvent.MatchString(strings.ToLower(strings.TrimSpace(event))) || len(subject) > 256 || len(body) == 0 || len(body) > commercialMaxBody || strings.ContainsAny(subject, "\r\n") {
		return nil, common.NewError("notification payload is invalid")
	}
	ciphertext, err := encryptPanelSecret("notification-delivery-v1", body)
	if err != nil {
		return nil, err
	}
	row := &model.NotificationDelivery{EndpointID: endpoint.ID, Event: strings.ToLower(strings.TrimSpace(event)), Subject: strings.TrimSpace(subject), Body: ciphertext, Status: "pending", NextAttemptAt: time.Now().UnixMilli()}
	if err := tx.Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func notificationEndpointView(row *model.NotificationEndpoint) *NotificationEndpointView {
	if row == nil {
		return nil
	}
	view := &NotificationEndpointView{ID: row.ID, Channel: row.Channel, Enabled: row.Enabled, VerifiedAt: row.VerifiedAt, CreatedAt: row.CreatedAt}
	if row.VerifiedAt == 0 {
		view.VerificationExpiresAt = row.VerificationExpiresAt
	}
	return view
}

// ProcessDue claims and delivers a bounded batch. The delivery contract is
// at-least-once: an interrupted external call can be retried after the lease,
// while stable provider Message-IDs make duplicate email easier to collapse.
func (NotifierService) ProcessDue(limit int) error {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	db := database.GetDB()
	if db == nil {
		return nil
	}
	now := time.Now().UnixMilli()
	if err := db.Model(&model.NotificationDelivery{}).Where("status = ? AND next_attempt_at <= ?", "processing", now).Updates(map[string]any{"status": "retry", "last_error": "delivery lease expired"}).Error; err != nil {
		return err
	}
	var rows []model.NotificationDelivery
	if err := db.Where("status IN ? AND next_attempt_at <= ?", []string{"pending", "retry"}, now).Order("id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		leaseUntil := time.Now().Add(notificationLease).UnixMilli()
		claim := db.Model(&model.NotificationDelivery{}).Where("id = ? AND status IN ? AND next_attempt_at <= ?", row.ID, []string{"pending", "retry"}, time.Now().UnixMilli()).Updates(map[string]any{"status": "processing", "next_attempt_at": leaseUntil})
		if claim.Error != nil || claim.RowsAffected != 1 {
			continue
		}
		(NotifierService{}).deliver(row.ID)
	}
	return nil
}

func (NotifierService) deliver(deliveryID int) {
	db := database.GetDB()
	var delivery model.NotificationDelivery
	if err := db.First(&delivery, deliveryID).Error; err != nil {
		return
	}
	var endpoint model.NotificationEndpoint
	if err := db.First(&endpoint, delivery.EndpointID).Error; err != nil {
		recordNotificationFailure(&delivery, "notification destination is unavailable", true)
		return
	}
	if (!endpoint.Enabled || endpoint.VerifiedAt == 0) && delivery.Event != "endpoint.verify" {
		recordNotificationFailure(&delivery, "notification destination is disabled", true)
		return
	}
	if delivery.Event == "endpoint.verify" && (endpoint.VerificationHash == "" || endpoint.VerificationExpiresAt < time.Now().UnixMilli()) {
		recordNotificationFailure(&delivery, "notification verification expired", true)
		return
	}
	address, err := decryptPanelSecret("notification-endpoint-v1", endpoint.AddressEncrypted)
	if err != nil {
		recordNotificationFailure(&delivery, "notification destination cannot be decrypted", true)
		return
	}
	body, err := decryptPanelSecret("notification-delivery-v1", delivery.Body)
	if err != nil {
		recordNotificationFailure(&delivery, "notification content cannot be decrypted", true)
		return
	}
	provider, err := loadNotificationProvider(endpoint.Channel)
	if err != nil {
		// Configuration is an administrator lifecycle concern, not a provider
		// attempt. Retain the durable outbox until the fixed adapter is enabled.
		deferNotificationUntilConfigured(&delivery)
		return
	}
	if err := sendNotification(context.Background(), endpoint.Channel, provider, address, delivery.Subject, body, delivery.ID); err != nil {
		recordNotificationFailure(&delivery, "notification provider delivery failed", false)
		return
	}
	_ = db.Model(&model.NotificationDelivery{}).Where("id = ? AND status = ?", delivery.ID, "processing").Updates(map[string]any{"status": "delivered", "delivered_at": time.Now().UnixMilli(), "last_error": ""}).Error
}

func deferNotificationUntilConfigured(delivery *model.NotificationDelivery) {
	if delivery == nil {
		return
	}
	_ = database.GetDB().Model(&model.NotificationDelivery{}).Where("id = ? AND status = ?", delivery.ID, "processing").Updates(map[string]any{
		"status": "retry", "next_attempt_at": time.Now().Add(5 * time.Minute).UnixMilli(), "last_error": "notification channel is not configured",
	}).Error
}

func recordNotificationFailure(delivery *model.NotificationDelivery, reason string, terminal bool) {
	if delivery == nil {
		return
	}
	attempts := delivery.Attempts + 1
	values := map[string]any{"attempts": attempts, "last_error": reason}
	if terminal || attempts >= notificationMaxAttempts {
		values["status"] = "failed"
	} else {
		values["status"] = "retry"
		values["next_attempt_at"] = time.Now().Add(time.Minute * time.Duration(1<<minNotification(attempts-1, 6))).UnixMilli()
	}
	_ = database.GetDB().Model(&model.NotificationDelivery{}).Where("id = ? AND status = ?", delivery.ID, "processing").Updates(values).Error
}

func minNotification(a, b int) int {
	if a < b {
		return a
	}
	return b
}
