package service

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/mail"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	cryptoutil "github.com/Dark-Sky07/phoenix/internal/util/crypto"
	"github.com/Dark-Sky07/phoenix/internal/util/random"
	"gorm.io/gorm"
)

const (
	customerSessionTTL = 30 * 24 * time.Hour
	commercialMaxBody  = 16 * 1024
)

var commercialSlug = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)

// CustomerPortalService owns the identity boundary used by the public portal.
type CustomerPortalService struct{}

type CustomerSessionCredentials struct {
	Token string
	CSRF  string
}

func normalizeCustomerEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 {
		return "", common.NewError("a valid email address is required")
	}
	return email, nil
}

func validateCustomerPassword(password string) error {
	if len(password) < 12 || len(password) > 128 {
		return common.NewError("password must be between 12 and 128 characters")
	}
	if strings.IndexFunc(password, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return common.NewError("password contains an invalid character")
	}
	return nil
}

func (CustomerPortalService) Register(email, password string) (*model.CustomerAccount, error) {
	email, err := normalizeCustomerEmail(email)
	if err != nil {
		return nil, err
	}
	if err := validateCustomerPassword(password); err != nil {
		return nil, err
	}
	hash, err := cryptoutil.HashPasswordAsBcrypt(password)
	if err != nil {
		return nil, err
	}
	account := &model.CustomerAccount{Email: email, PasswordHash: hash, State: "active"}
	if err := database.GetDB().Create(account).Error; err != nil {
		return nil, common.NewError("an account with this email already exists")
	}
	return account, nil
}

func (CustomerPortalService) Authenticate(email, password, ip, userAgent string) (*model.CustomerAccount, *CustomerSessionCredentials, error) {
	email, err := normalizeCustomerEmail(email)
	if err != nil {
		return nil, nil, common.NewError("invalid email or password")
	}
	var account model.CustomerAccount
	if err := database.GetDB().Where("email = ?", email).First(&account).Error; err != nil || account.State != "active" || !cryptoutil.CheckPasswordHash(account.PasswordHash, password) {
		return nil, nil, common.NewError("invalid email or password")
	}
	credentials, err := (CustomerPortalService{}).CreateSession(&account, ip, userAgent)
	if err != nil {
		return nil, nil, err
	}
	return &account, credentials, nil
}

// CreateSession starts a fresh opaque session after an already-authenticated portal action.
func (CustomerPortalService) CreateSession(account *model.CustomerAccount, ip, userAgent string) (*CustomerSessionCredentials, error) {

	if account == nil || account.ID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	token, csrf := random.Seq(48), random.Seq(48)
	now := time.Now().UnixMilli()
	row := model.CustomerSession{
		AccountID: account.ID, SessionHash: cryptoutil.HashTokenSHA256(token), CSRFHash: cryptoutil.HashTokenSHA256(csrf),
		LoginEpoch: account.LoginEpoch, IP: strings.TrimSpace(ip), UserAgent: userAgent, LastSeenAt: now,
		ExpiresAt: time.Now().Add(customerSessionTTL).UnixMilli(),
	}
	if err := database.GetDB().Create(&row).Error; err != nil {
		return nil, err
	}
	return &CustomerSessionCredentials{Token: token, CSRF: csrf}, nil
}

// LookupSession is fail-closed: expired, revoked, disabled and epoch-mismatched
// sessions all return nil without disclosing which condition applied.
func (CustomerPortalService) LookupSession(token string) (*model.CustomerAccount, *model.CustomerSession, error) {
	if strings.TrimSpace(token) == "" {
		return nil, nil, nil
	}
	var session model.CustomerSession
	if err := database.GetDB().Where("session_hash = ?", cryptoutil.HashTokenSHA256(token)).First(&session).Error; err != nil {
		return nil, nil, nil
	}
	var account model.CustomerAccount
	if err := database.GetDB().First(&account, session.AccountID).Error; err != nil || account.State != "active" || account.LoginEpoch != session.LoginEpoch || session.ExpiresAt <= time.Now().UnixMilli() {
		return nil, nil, nil
	}
	return &account, &session, nil
}

func (CustomerPortalService) VerifyCSRF(session *model.CustomerSession, raw string) bool {
	return session != nil && strings.TrimSpace(raw) != "" && cryptoutil.HashTokenSHA256(raw) == session.CSRFHash
}

func (CustomerPortalService) Logout(token string) {
	if strings.TrimSpace(token) != "" {
		_ = database.GetDB().Where("session_hash = ?", cryptoutil.HashTokenSHA256(token)).Delete(&model.CustomerSession{}).Error
	}
}

// ShopProductService maintains the fixed-price reviewed product catalogue.
type ShopProductService struct{}

func normalizeShopProduct(product *model.ShopProduct) error {
	if product == nil {
		return common.NewError("product is required")
	}
	product.Slug = strings.ToLower(strings.TrimSpace(product.Slug))
	product.Name = strings.TrimSpace(product.Name)
	product.Description = strings.TrimSpace(product.Description)
	product.Currency = strings.ToUpper(strings.TrimSpace(product.Currency))
	if !commercialSlug.MatchString(product.Slug) {
		return common.NewError("product slug must contain only lowercase letters, numbers and hyphens")
	}
	if product.Name == "" || len(product.Name) > 128 || len(product.Description) > 1024 {
		return common.NewError("product name or description is invalid")
	}
	if product.TemplateID <= 0 || len(product.Currency) != 3 || product.AmountMinor <= 0 || product.AmountMinor > 1_000_000_000_000 {
		return common.NewError("product price, currency or template is invalid")
	}
	var template model.UserTemplate
	if err := database.GetDB().First(&template, product.TemplateID).Error; err != nil || len(template.InboundIds) == 0 {
		return common.NewError("product template is unavailable or has no inbounds")
	}
	return nil
}

func (ShopProductService) Create(product *model.ShopProduct) (*model.ShopProduct, error) {
	if err := normalizeShopProduct(product); err != nil {
		return nil, err
	}
	product.ID = 0
	if err := database.GetDB().Create(product).Error; err != nil {
		return nil, common.NewError("product slug already exists")
	}
	return product, nil
}

func (ShopProductService) Update(id int, input *model.ShopProduct) (*model.ShopProduct, error) {
	if id <= 0 || normalizeShopProduct(input) != nil {
		return nil, common.NewError("invalid product")
	}
	var row model.ShopProduct
	if err := database.GetDB().First(&row, id).Error; err != nil {
		return nil, common.NewError("product not found")
	}
	row.Slug, row.Name, row.Description, row.TemplateID = input.Slug, input.Name, input.Description, input.TemplateID
	row.Currency, row.AmountMinor, row.Active, row.SortOrder = input.Currency, input.AmountMinor, input.Active, input.SortOrder
	if err := database.GetDB().Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (ShopProductService) Catalog(activeOnly bool) ([]model.ShopProduct, error) {
	query := database.GetDB().Order("sort_order asc, id asc")
	if activeOnly {
		query = query.Where("active = ?", true)
	}
	var products []model.ShopProduct
	if err := query.Find(&products).Error; err != nil {
		return nil, err
	}
	return products, nil
}

// NotifierService provides the durable, non-networking half of multi-channel
// delivery. Fixed adapters consume ProcessDue in a later layer; no request path
// makes an outbound call.
type NotifierService struct{}

func normalizeNotificationChannel(channel string) (string, error) {
	channel = strings.ToLower(strings.TrimSpace(channel))
	switch channel {
	case "email", "telegram", "sms":
		return channel, nil
	default:
		return "", common.NewError("unsupported notification channel")
	}
}

func notificationAddressHash(channel, value string) string {
	sum := sha256.Sum256([]byte("phoenix-notification-address-v1\x00" + channel + "\x00" + value))
	return hex.EncodeToString(sum[:])
}

func (NotifierService) AddEndpoint(accountID int, channel, address string) (*model.NotificationEndpoint, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	channel, err := normalizeNotificationChannel(channel)
	if err != nil {
		return nil, err
	}
	address = strings.TrimSpace(address)
	if address == "" || len(address) > 254 || strings.IndexFunc(address, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return nil, common.NewError("notification address is invalid")
	}
	if channel == "email" {
		address, err = normalizeCustomerEmail(address)
		if err != nil {
			return nil, err
		}
	}
	ciphertext, err := encryptPanelSecret("notification-endpoint-v1", address)
	if err != nil {
		return nil, err
	}
	row := &model.NotificationEndpoint{CustomerAccountID: accountID, Channel: channel, AddressEncrypted: ciphertext, AddressHash: notificationAddressHash(channel, address)}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, common.NewError("notification destination already exists")
	}
	return row, nil
}

func (NotifierService) Queue(endpointID int, event, subject, body string) (*model.NotificationDelivery, error) {
	if endpointID <= 0 || len(event) == 0 || len(event) > 96 || len(subject) > 256 || len(body) == 0 || len(body) > commercialMaxBody {
		return nil, common.NewError("notification payload is invalid")
	}
	var endpoint model.NotificationEndpoint
	if err := database.GetDB().Where("id = ? AND enabled = ? AND verified_at > 0", endpointID, true).First(&endpoint).Error; err != nil {
		return nil, common.NewError("verified notification destination is required")
	}
	row := &model.NotificationDelivery{EndpointID: endpointID, Event: strings.ToLower(strings.TrimSpace(event)), Subject: strings.TrimSpace(subject), Body: body, Status: "pending", NextAttemptAt: time.Now().UnixMilli()}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// AddonCatalogService owns the curated manifest lifecycle. No method accepts an
// artifact, URL, command, environment, script or executable payload.
type AddonCatalogService struct{}

type addonManifest struct {
	Key          string   `json:"key"`
	Version      string   `json:"version"`
	Title        string   `json:"title"`
	Capabilities []string `json:"capabilities"`
}

var allowedAddonCapabilities = map[string]struct{}{
	"customer-portal-widget": {}, "notification-template": {}, "shop-catalog-decoration": {},
}

func canonicalAddonManifest(raw string) ([]byte, addonManifest, error) {
	if len(raw) == 0 || len(raw) > 16*1024 {
		return nil, addonManifest{}, common.NewError("addon manifest is invalid")
	}
	var manifest addonManifest
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return nil, addonManifest{}, common.NewError("addon manifest must be JSON")
	}
	manifest.Key, manifest.Version, manifest.Title = strings.TrimSpace(manifest.Key), strings.TrimSpace(manifest.Version), strings.TrimSpace(manifest.Title)
	if !commercialSlug.MatchString(manifest.Key) || manifest.Version == "" || len(manifest.Version) > 64 || manifest.Title == "" || len(manifest.Title) > 128 || len(manifest.Capabilities) == 0 || len(manifest.Capabilities) > 8 {
		return nil, addonManifest{}, common.NewError("addon manifest fields are invalid")
	}
	seen := map[string]struct{}{}
	for i := range manifest.Capabilities {
		manifest.Capabilities[i] = strings.TrimSpace(manifest.Capabilities[i])
		if _, ok := allowedAddonCapabilities[manifest.Capabilities[i]]; !ok {
			return nil, addonManifest{}, common.NewError("addon manifest contains an unsupported capability")
		}
		if _, ok := seen[manifest.Capabilities[i]]; ok {
			return nil, addonManifest{}, common.NewError("addon manifest repeats a capability")
		}
		seen[manifest.Capabilities[i]] = struct{}{}
	}
	sort.Strings(manifest.Capabilities)
	canonical, err := json.Marshal(manifest)
	if err != nil {
		return nil, addonManifest{}, err
	}
	return canonical, manifest, nil
}

func (AddonCatalogService) AddPublisher(keyID, name, encodedPublicKey string) (*model.AddonPublisher, error) {
	keyID, name = strings.TrimSpace(keyID), strings.TrimSpace(name)
	key, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(encodedPublicKey))
	if err != nil || len(key) != ed25519.PublicKeySize || !commercialSlug.MatchString(keyID) || name == "" || len(name) > 128 {
		return nil, common.NewError("publisher identity is invalid")
	}
	row := &model.AddonPublisher{KeyID: keyID, Name: name, PublicKey: base64.RawStdEncoding.EncodeToString(key), Enabled: false}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, common.NewError("publisher key already exists")
	}
	return row, nil
}

func (AddonCatalogService) Publish(publisherID int, rawManifest, signature string) (*model.AddonRelease, error) {
	if publisherID <= 0 {
		return nil, common.NewError("invalid publisher")
	}
	var publisher model.AddonPublisher
	if err := database.GetDB().Where("id = ? AND enabled = ?", publisherID, true).First(&publisher).Error; err != nil {
		return nil, common.NewError("approved publisher is required")
	}
	canonical, manifest, err := canonicalAddonManifest(rawManifest)
	if err != nil {
		return nil, err
	}
	publicKey, _ := base64.RawStdEncoding.DecodeString(publisher.PublicKey)
	signatureBytes, err := base64.RawStdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(publicKey), canonical, signatureBytes) {
		return nil, common.NewError("addon signature is invalid")
	}
	digest := sha256.Sum256(canonical)
	row := &model.AddonRelease{PublisherID: publisherID, AddonKey: manifest.Key, Version: manifest.Version, Manifest: string(canonical), Digest: hex.EncodeToString(digest[:]), Signature: base64.RawStdEncoding.EncodeToString(signatureBytes), State: "published"}
	if err := database.GetDB().Create(row).Error; err != nil {
		return nil, common.NewError("addon release already exists")
	}
	return row, nil
}

func (AddonCatalogService) SetInstallation(releaseID int, enabled bool) (*model.AddonInstallation, error) {
	if releaseID <= 0 {
		return nil, common.NewError("invalid addon release")
	}
	var release model.AddonRelease
	if err := database.GetDB().Where("id = ? AND state = ?", releaseID, "published").First(&release).Error; err != nil {
		return nil, common.NewError("published addon release is required")
	}
	row := model.AddonInstallation{AddonReleaseID: releaseID, Status: "disabled"}
	err := database.GetDB().Where("addon_release_id = ?", releaseID).First(&row).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	row.Status = map[bool]string{true: "enabled", false: "disabled"}[enabled]
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if err := database.GetDB().Create(&row).Error; err != nil {
			return nil, err
		}
	} else if err := database.GetDB().Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}
