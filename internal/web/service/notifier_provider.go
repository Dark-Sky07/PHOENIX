package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/smtp"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"gorm.io/gorm/clause"
)

var (
	notificationTelegramToken = regexp.MustCompile(`^[0-9]{6,16}:[A-Za-z0-9_-]{20,200}$`)
	notificationTwilioSID     = regexp.MustCompile(`^AC[0-9a-fA-F]{32}$`)
	notificationTwilioToken   = regexp.MustCompile(`^[A-Za-z0-9]{32}$`)
)

// NotificationProviderConfig is deliberately a closed configuration surface.
// Email supports only TLS/STARTTLS SMTP on public hosts, Telegram only the
// official Bot API, and SMS only Twilio's fixed HTTPS endpoint.
type NotificationProviderConfig struct {
	Enabled bool `json:"enabled"`

	EmailFrom    string `json:"emailFrom,omitempty"`
	SMTPHost     string `json:"smtpHost,omitempty"`
	SMTPPort     int    `json:"smtpPort,omitempty"`
	SMTPUsername string `json:"smtpUsername,omitempty"`
	SMTPPassword string `json:"smtpPassword,omitempty"`

	TelegramBotToken string `json:"telegramBotToken,omitempty"`

	TwilioAccountSID string `json:"twilioAccountSid,omitempty"`
	TwilioAuthToken  string `json:"twilioAuthToken,omitempty"`
	TwilioFrom       string `json:"twilioFrom,omitempty"`
}

type NotificationProviderView struct {
	Channel      string `json:"channel"`
	Enabled      bool   `json:"enabled"`
	Configured   bool   `json:"configured"`
	EmailFrom    string `json:"emailFrom,omitempty"`
	SMTPHost     string `json:"smtpHost,omitempty"`
	SMTPPort     int    `json:"smtpPort,omitempty"`
	SMTPUsername string `json:"smtpUsername,omitempty"`
	TwilioFrom   string `json:"twilioFrom,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

func (NotifierService) ConfigureProvider(channel string, config NotificationProviderConfig) (*NotificationProviderView, error) {
	channel, err := normalizeNotificationChannel(channel)
	if err != nil {
		return nil, err
	}
	if err := validateNotificationProviderConfig(channel, &config); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	ciphertext, err := encryptPanelSecret("notification-provider-v1", string(payload))
	if err != nil {
		return nil, err
	}
	row := model.NotificationProvider{Channel: channel, ConfigEncrypted: ciphertext, Enabled: config.Enabled}
	if err := database.GetDB().Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "channel"}}, DoUpdates: clause.Assignments(map[string]any{"config_encrypted": ciphertext, "enabled": config.Enabled, "updated_at": time.Now().UnixMilli()})}).Create(&row).Error; err != nil {
		return nil, err
	}
	var persisted model.NotificationProvider
	if err := database.GetDB().Where("channel = ?", channel).First(&persisted).Error; err != nil {
		return nil, err
	}
	return notificationProviderView(&persisted, &config), nil
}

func (NotifierService) ListProviders() ([]NotificationProviderView, error) {
	var rows []model.NotificationProvider
	if err := database.GetDB().Order("channel ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	byChannel := make(map[string]model.NotificationProvider, len(rows))
	for _, row := range rows {
		byChannel[row.Channel] = row
	}
	out := make([]NotificationProviderView, 0, 3)
	for _, channel := range []string{"email", "telegram", "sms"} {
		row, exists := byChannel[channel]
		if !exists {
			out = append(out, NotificationProviderView{Channel: channel})
			continue
		}
		config, err := decryptNotificationProvider(&row)
		if err != nil {
			out = append(out, NotificationProviderView{Channel: channel, Enabled: false, Configured: false, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt})
			continue
		}
		out = append(out, *notificationProviderView(&row, config))
	}
	return out, nil
}

func notificationProviderView(row *model.NotificationProvider, config *NotificationProviderConfig) *NotificationProviderView {
	if row == nil || config == nil {
		return nil
	}
	return &NotificationProviderView{Channel: row.Channel, Enabled: row.Enabled, Configured: row.ConfigEncrypted != "", EmailFrom: config.EmailFrom, SMTPHost: config.SMTPHost, SMTPPort: config.SMTPPort, SMTPUsername: config.SMTPUsername, TwilioFrom: config.TwilioFrom, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func validateNotificationProviderConfig(channel string, config *NotificationProviderConfig) error {
	if config == nil {
		return common.NewError("notification provider configuration is required")
	}
	switch channel {
	case "email":
		from, err := normalizeNotificationAddress("email", config.EmailFrom)
		if err != nil {
			return common.NewError("email sender is invalid")
		}
		config.EmailFrom = from
		config.SMTPHost = strings.TrimSpace(strings.ToLower(config.SMTPHost))
		if config.SMTPHost == "" || len(config.SMTPHost) > 253 || ensurePublicWebhookHost(config.SMTPHost) != nil || (config.SMTPPort != 465 && config.SMTPPort != 587) || len(config.SMTPUsername) > 254 || len(config.SMTPPassword) > 512 {
			return common.NewError("secure SMTP configuration is invalid")
		}
	case "telegram":
		config.TelegramBotToken = strings.TrimSpace(config.TelegramBotToken)
		if !notificationTelegramToken.MatchString(config.TelegramBotToken) {
			return common.NewError("telegram bot token is invalid")
		}
	case "sms":
		config.TwilioAccountSID = strings.TrimSpace(config.TwilioAccountSID)
		config.TwilioAuthToken = strings.TrimSpace(config.TwilioAuthToken)
		from, err := normalizeNotificationAddress("sms", config.TwilioFrom)
		if err != nil || !notificationTwilioSID.MatchString(config.TwilioAccountSID) || !notificationTwilioToken.MatchString(config.TwilioAuthToken) {
			return common.NewError("Twilio SMS configuration is invalid")
		}
		config.TwilioFrom = from
	}
	return nil
}

func loadNotificationProvider(channel string) (*NotificationProviderConfig, error) {
	var row model.NotificationProvider
	if err := database.GetDB().Where("channel = ? AND enabled = ?", channel, true).First(&row).Error; err != nil {
		return nil, err
	}
	return decryptNotificationProvider(&row)
}

func decryptNotificationProvider(row *model.NotificationProvider) (*NotificationProviderConfig, error) {
	if row == nil || row.ConfigEncrypted == "" {
		return nil, errors.New("notification provider configuration is unavailable")
	}
	plain, err := decryptPanelSecret("notification-provider-v1", row.ConfigEncrypted)
	if err != nil {
		return nil, err
	}
	var config NotificationProviderConfig
	decoder := json.NewDecoder(strings.NewReader(plain))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return nil, err
	}
	if err := validateNotificationProviderConfig(row.Channel, &config); err != nil {
		return nil, err
	}
	return &config, nil
}

// notificationSender is swapped only by lifecycle tests. Production has one
// fixed adapter per channel; admins cannot upload code or choose arbitrary URLs.
var notificationSender = sendNotificationProduction

func sendNotification(ctx context.Context, channel string, config *NotificationProviderConfig, address, subject, body string, deliveryID int) error {
	return notificationSender(ctx, channel, config, address, subject, body, deliveryID)
}

func sendNotificationProduction(ctx context.Context, channel string, config *NotificationProviderConfig, address, subject, body string, deliveryID int) error {
	if config == nil {
		return errors.New("notification provider is unavailable")
	}
	switch channel {
	case "email":
		return sendSMTPNotification(ctx, config, address, subject, body, deliveryID)
	case "telegram":
		return sendTelegramNotification(ctx, config, address, subject, body)
	case "sms":
		return sendTwilioNotification(ctx, config, address, subject, body)
	default:
		return errors.New("unsupported notification channel")
	}
}

func dialPublicNotification(ctx context.Context, host, port string) (net.Conn, error) {
	if err := ensurePublicWebhookHost(host); err != nil {
		return nil, err
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("notification host cannot be resolved")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, ip := range ips {
		parsed, ok := netipAddr(ip)
		if !ok || !isPublicWebhookIP(parsed) {
			return nil, errors.New("notification host resolved to non-public address")
		}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("notification host has no public address")
	}
	return nil, lastErr
}

// netipAddr is a small adapter that keeps the IP parsing branch obvious at each
// dial site without ever accepting an unresolved or private destination.
func netipAddr(ip net.IP) (netip.Addr, bool) { return netip.AddrFromSlice(ip) }

func sendSMTPNotification(ctx context.Context, config *NotificationProviderConfig, recipient, subject, body string, deliveryID int) error {
	if _, err := normalizeNotificationAddress("email", recipient); err != nil || strings.ContainsAny(subject, "\r\n") {
		return errors.New("invalid email notification")
	}
	conn, err := dialPublicNotification(ctx, config.SMTPHost, strconv.Itoa(config.SMTPPort))
	if err != nil {
		return err
	}
	defer conn.Close()
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: config.SMTPHost}
	if config.SMTPPort == 465 {
		conn = tls.Client(conn, tlsConfig)
		if err := conn.(*tls.Conn).HandshakeContext(ctx); err != nil {
			return err
		}
	}
	client, err := smtp.NewClient(conn, config.SMTPHost)
	if err != nil {
		return err
	}
	defer client.Quit()
	if config.SMTPPort == 587 {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP server does not offer STARTTLS")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return err
		}
	}
	if config.SMTPUsername != "" {
		if err := client.Auth(smtp.PlainAuth("", config.SMTPUsername, config.SMTPPassword, config.SMTPHost)); err != nil {
			return err
		}
	}
	if err := client.Mail(config.EmailFrom); err != nil {
		return err
	}
	if err := client.Rcpt(recipient); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	domain := strings.TrimPrefix(strings.SplitN(config.EmailFrom, "@", 2)[1], "[")
	message := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: <phoenix-notification-%d@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s", config.EmailFrom, recipient, subject, deliveryID, domain, body)
	if _, err := io.WriteString(writer, message); err != nil {
		_ = writer.Close()
		return err
	}
	return writer.Close()
}

func sendTelegramNotification(ctx context.Context, config *NotificationProviderConfig, chatID, subject, body string) error {
	if !notificationTelegramAddress.MatchString(chatID) || !notificationTelegramToken.MatchString(config.TelegramBotToken) {
		return errors.New("invalid telegram notification")
	}
	form := url.Values{"chat_id": {chatID}, "text": {strings.TrimSpace(subject + "\n\n" + body)}, "disable_web_page_preview": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+config.TelegramBotToken+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := safeWebhookHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("telegram provider rejected message")
	}
	return nil
}

func sendTwilioNotification(ctx context.Context, config *NotificationProviderConfig, recipient, subject, body string) error {
	if !notificationSMSAddress.MatchString(recipient) || !notificationTwilioSID.MatchString(config.TwilioAccountSID) || !notificationTwilioToken.MatchString(config.TwilioAuthToken) || !notificationSMSAddress.MatchString(config.TwilioFrom) {
		return errors.New("invalid SMS notification")
	}
	text := strings.TrimSpace(subject + "\n" + body)
	if len(text) > 1600 {
		text = text[:1600]
	}
	form := url.Values{"To": {recipient}, "From": {config.TwilioFrom}, "Body": {text}}
	endpoint := "https://api.twilio.com/2010-04-01/Accounts/" + config.TwilioAccountSID + "/Messages.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(config.TwilioAccountSID, config.TwilioAuthToken)
	resp, err := safeWebhookHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("SMS provider rejected message")
	}
	return nil
}
