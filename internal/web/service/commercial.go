package service

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/mail"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	cryptoutil "github.com/Dark-Sky07/phoenix/internal/util/crypto"
	moneycurrency "github.com/Dark-Sky07/phoenix/internal/util/currency"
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

// RefreshCSRF issues a new opaque CSRF token for an existing portal session.
// The raw token is returned only to the browser that already proved possession
// of the HttpOnly session cookie; the database continues to store only its
// digest. This lets a long-lived customer session recover safely after a page
// reload without accepting cookie-only state-changing requests.
func (CustomerPortalService) RefreshCSRF(session *model.CustomerSession) (string, error) {
	if session == nil || session.ID <= 0 || strings.TrimSpace(session.SessionHash) == "" {
		return "", common.NewError("customer session is unavailable")
	}
	raw := random.Seq(48)
	digest := cryptoutil.HashTokenSHA256(raw)
	result := database.GetDB().Model(&model.CustomerSession{}).Where("id = ? AND session_hash = ?", session.ID, session.SessionHash).Update("csrf_hash", digest)
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != 1 {
		return "", common.NewError("customer session is unavailable")
	}
	session.CSRFHash = digest
	return raw, nil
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

// ShopCheckoutOrder is the customer-safe payment handoff. It never exposes the
// client template, account password, payment webhook secret, or panel settings.
type ShopCheckoutOrder struct {
	OrderID     string  `json:"orderId"`
	PaymentID   string  `json:"paymentId"`
	Amount      float64 `json:"amount"`
	AmountMinor int64   `json:"amountMinor"`
	Currency    string  `json:"currency"`
	Status      string  `json:"status"`
	GatewayURL  string  `json:"gatewayUrl,omitempty"`
	PayInfo     string  `json:"payInfo,omitempty"`
}

type shopProductSnapshot struct {
	Product  model.ShopProduct  `json:"product"`
	Template model.UserTemplate `json:"template"`
}

// CreateOrder snapshots a reviewed product before the customer sees a payment
// handoff. A product or template edit after this point cannot change the price
// or entitlement of this order.
func (ShopProductService) CreateOrder(accountID, productID int) (*ShopCheckoutOrder, error) {
	if accountID <= 0 || productID <= 0 {
		return nil, common.NewError("invalid shop order")
	}
	db := database.GetDB()
	var product model.ShopProduct
	if err := db.Where("id = ? AND active = ?", productID, true).First(&product).Error; err != nil {
		return nil, common.NewError("shop product is unavailable")
	}
	var template model.UserTemplate
	if err := db.First(&template, product.TemplateID).Error; err != nil || len(template.InboundIds) == 0 {
		return nil, common.NewError("shop product template is unavailable")
	}
	var account model.CustomerAccount
	if err := db.Where("id = ? AND state = ?", accountID, "active").First(&account).Error; err != nil {
		return nil, common.NewError("customer account is unavailable")
	}
	snapshot, err := json.Marshal(shopProductSnapshot{Product: product, Template: template})
	if err != nil || len(snapshot) > commercialMaxBody {
		return nil, common.NewError("shop product snapshot is invalid")
	}
	// Product prices are minor units. Conversion is exact for the bounded
	// commercial price range and preserves the existing payment webhook shape.
	amount := float64(product.AmountMinor) / math.Pow10(moneycurrency.FractionDigits(product.Currency))
	if amount <= 0 || math.IsInf(amount, 0) || math.IsNaN(amount) {
		return nil, common.NewError("shop product amount is invalid")
	}
	paymentID, orderID := "sh_"+random.Seq(18), "shop_"+random.Seq(18)
	order := model.ShopOrder{PublicID: orderID, CustomerAccountID: account.ID, ProductID: product.ID, ProductSnapshot: string(snapshot), PaymentOrderID: paymentID, AmountMinor: product.AmountMinor, Currency: product.Currency, Status: "pending_payment"}
	payment := model.PaymentOrder{OrderId: paymentID, Gateway: "shop", TargetType: "shop_product", TargetRef: orderID, Amount: amount, Currency: product.Currency, Status: "pending"}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&payment).Error; err != nil {
			return err
		}
		return tx.Create(&order).Error
	}); err != nil {
		return nil, err
	}
	cfg, _ := loadCheckoutConfig()
	out := &ShopCheckoutOrder{OrderID: orderID, PaymentID: paymentID, Amount: amount, AmountMinor: order.AmountMinor, Currency: order.Currency, Status: order.Status}
	if cfg != nil {
		out.PayInfo = cfg.payInfo
		if cfg.gatewayURL != "" {
			out.GatewayURL = strings.NewReplacer("{orderId}", paymentID, "{amount}", strconv.FormatFloat(amount, 'f', -1, 64), "{ref}", account.Email).Replace(cfg.gatewayURL)
		}
	}
	if out.GatewayURL == "" && out.PayInfo == "" {
		out.PayInfo = "Contact your provider to complete the payment."
	}
	return out, nil
}

func (ShopProductService) ListOrders(accountID int, limit int) ([]ShopCheckoutOrder, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var rows []model.ShopOrder
	if err := database.GetDB().Where("customer_account_id = ?", accountID).Order("id desc").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ShopCheckoutOrder, 0, len(rows))
	for _, row := range rows {
		out = append(out, ShopCheckoutOrder{OrderID: row.PublicID, PaymentID: row.PaymentOrderID, AmountMinor: row.AmountMinor, Currency: row.Currency, Amount: float64(row.AmountMinor) / math.Pow10(moneycurrency.FractionDigits(row.Currency)), Status: row.Status})
	}
	return out, nil
}

// ProcessPayment records a verified shop payment atomically. Fulfillment is a
// separate durable lifecycle: a gateway callback must never directly execute
// customer provisioning or retry a possibly-applied runtime mutation.
func (ShopProductService) ProcessPayment(p PaymentWebhookPayload) (*model.PaymentOrder, error) {
	if math.IsNaN(p.Amount) || math.IsInf(p.Amount, 0) || p.Amount <= 0 {
		return nil, common.NewError("invalid payment amount")
	}
	db := database.GetDB()
	var result model.PaymentOrder
	var paidAccountID int
	var paidOrderID string
	err := db.Transaction(func(tx *gorm.DB) error {
		var payment model.PaymentOrder
		if err := tx.Where("order_id = ?", p.OrderId).First(&payment).Error; err != nil {
			return common.NewError("shop payment order not found")
		}
		if payment.TargetType != "shop_product" {
			return common.NewError("payment order target changed")
		}
		if payment.Status == "completed" {
			result = payment
			return nil
		}
		if payment.Status != "pending" {
			return common.NewError("shop payment requires operator reconciliation")
		}
		tolerance := 0.5 / math.Pow10(moneycurrency.FractionDigits(payment.Currency))
		if math.Abs(payment.Amount-p.Amount) > tolerance {
			return common.NewError("webhook amount does not match pending shop order")
		}
		var order model.ShopOrder
		if err := tx.Where("payment_order_id = ? AND public_id = ?", payment.OrderId, payment.TargetRef).First(&order).Error; err != nil {
			return common.NewError("shop order is unavailable")
		}
		if order.Status == "fulfilled" || order.Status == "paid_pending_fulfillment" {
			// A completed payment paired with a retained fulfillment state is an
			// idempotent callback, not a second entitlement.
			if err := tx.Model(&payment).Where("status = ?", "pending").Update("status", "completed").Error; err != nil {
				return err
			}
			payment.Status = "completed"
			result = payment
			return nil
		}
		if order.Status != "pending_payment" {
			return common.NewError("shop order requires operator reconciliation")
		}
		now := time.Now().UnixMilli()
		if err := tx.Model(&model.PaymentOrder{}).Where("id = ? AND status = ?", payment.Id, "pending").Updates(map[string]any{"status": "completed", "gateway": strings.TrimSpace(p.Gateway)}).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ShopOrder{}).Where("id = ? AND status = ?", order.ID, "pending_payment").Updates(map[string]any{"status": "paid_pending_fulfillment", "paid_at": now}).Error; err != nil {
			return err
		}
		payment.Status = "completed"
		result = payment
		paidAccountID, paidOrderID = order.CustomerAccountID, order.PublicID
		return nil
	})
	if err != nil {
		return nil, err
	}
	if paidAccountID > 0 {
		(NotifierService{}).QueueForAccount(paidAccountID, "shop.order.paid", "Order payment confirmed", "Payment for order "+paidOrderID+" has been confirmed. Service provisioning will begin shortly.")
	}
	return &result, nil
}

const (
	shopFulfillmentLease       = 10 * time.Minute
	shopOrderPaidPending       = "paid_pending_fulfillment"
	shopOrderFulfilling        = "fulfilling"
	shopOrderReconciliation    = "fulfillment_reconciliation_required"
	customerServiceProvision   = "provisioning"
	customerServiceActive      = "active"
	customerServiceReconciling = "reconciliation_required"
)

// CustomerServiceView intentionally omits the subscription identity and
// connection links. Those credentials are returned only from the separately
// authorized link endpoint after the ownership check below.
type CustomerServiceView struct {
	ID          int    `json:"id"`
	OrderID     string `json:"orderId"`
	Status      string `json:"status"`
	CreatedAt   int64  `json:"createdAt"`
	FulfilledAt int64  `json:"fulfilledAt"`
}

// ListCustomerServices returns only the services owned by the portal account.
func (ShopProductService) ListCustomerServices(accountID int) ([]CustomerServiceView, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	var rows []CustomerServiceView
	err := database.GetDB().Table((model.CustomerService{}).TableName()+" AS cs").
		Select("cs.id, so.public_id AS order_id, cs.status, cs.created_at, so.fulfilled_at").
		Joins("JOIN shop_orders AS so ON so.id = cs.shop_order_id").
		Where("cs.customer_account_id = ?", accountID).
		Order("cs.id DESC").
		Find(&rows).Error
	return rows, err
}

// CustomerServiceLinks exposes a customer's own connection links only after
// both the account and the durable service ownership mapping have been checked.
func (ShopProductService) CustomerServiceLinks(accountID, serviceID int, host string) ([]string, error) {
	if accountID <= 0 || serviceID <= 0 {
		return nil, common.NewError("invalid customer service")
	}
	var row model.CustomerService
	if err := database.GetDB().Where("id = ? AND customer_account_id = ? AND status = ?", serviceID, accountID, customerServiceActive).First(&row).Error; err != nil {
		return nil, common.NewError("customer service is unavailable")
	}
	links, err := (&InboundService{}).GetAllClientLinks(host, row.ClientEmail)
	if err != nil {
		return nil, common.NewError("customer service links are temporarily unavailable")
	}
	return links, nil
}

// ProcessDueFulfillments durably claims paid orders before it changes client
// runtime state. Provisioning spans runtime and SQL and cannot be made one
// transaction: ambiguity is deliberately retained for administrator review,
// never retried automatically against a possibly-created client.
func (ShopProductService) ProcessDueFulfillments(limit int) error {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	db := database.GetDB()
	if db == nil {
		return nil
	}
	var candidates []model.ShopOrder
	if err := db.Where("status = ?", shopOrderPaidPending).Order("id ASC").Limit(limit).Find(&candidates).Error; err != nil {
		return err
	}
	for _, candidate := range candidates {
		now := time.Now()
		claim := db.Model(&model.ShopOrder{}).Where("id = ? AND status = ?", candidate.ID, shopOrderPaidPending).Updates(map[string]any{
			"status":                  shopOrderFulfilling,
			"fulfillment_attempts":    candidate.FulfillmentAttempts + 1,
			"fulfillment_lease_until": now.Add(shopFulfillmentLease).UnixMilli(),
			"fulfillment_error":       "",
		})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected != 1 {
			continue
		}
		if err := (ShopProductService{}).fulfillClaimedOrder(candidate.ID); err != nil {
			// A claimed fulfillment cannot be safely replayed. Record a concise
			// operator-facing state and continue with other independently paid
			// orders; do not make the scheduler spin on one order.
			if recordErr := markShopFulfillmentReconciliation(candidate.ID); recordErr != nil {
				return recordErr
			}
		}
	}
	return nil
}

func (ShopProductService) fulfillClaimedOrder(orderID int) error {
	db := database.GetDB()
	var order model.ShopOrder
	if err := db.Where("id = ? AND status = ?", orderID, shopOrderFulfilling).First(&order).Error; err != nil {
		return common.NewError("shop fulfillment claim is unavailable")
	}
	var snapshot shopProductSnapshot
	if err := json.Unmarshal([]byte(order.ProductSnapshot), &snapshot); err != nil || !validShopFulfillmentSnapshot(order, snapshot) {
		return common.NewError("shop order snapshot requires reconciliation")
	}
	mapping, err := ensureCustomerServiceIntent(&order)
	if err != nil {
		return err
	}
	if mapping.Status != customerServiceProvision {
		return common.NewError("shop customer service requires reconciliation")
	}
	client := clientFromShopTemplate(mapping, snapshot.Template)
	inboundSvc := InboundService{}
	needRestart, err := (&ClientService{}).Create(&inboundSvc, &ClientCreatePayload{Client: client, InboundIds: snapshot.Template.InboundIds})
	if err != nil {
		return err
	}
	if needRestart {
		(&XrayService{}).SetToNeedRestart()
	}
	now := time.Now().UnixMilli()
	err = db.Transaction(func(tx *gorm.DB) error {
		serviceUpdate := tx.Model(&model.CustomerService{}).Where("id = ? AND status = ?", mapping.ID, customerServiceProvision).Update("status", customerServiceActive)
		if serviceUpdate.Error != nil || serviceUpdate.RowsAffected != 1 {
			if serviceUpdate.Error != nil {
				return serviceUpdate.Error
			}
			return common.NewError("shop service state requires reconciliation")
		}
		orderUpdate := tx.Model(&model.ShopOrder{}).Where("id = ? AND status = ?", order.ID, shopOrderFulfilling).Updates(map[string]any{
			"status":                  "fulfilled",
			"fulfilled_at":            now,
			"fulfillment_lease_until": int64(0),
			"fulfillment_error":       "",
		})
		if orderUpdate.Error != nil {
			return orderUpdate.Error
		}
		if orderUpdate.RowsAffected != 1 {
			return common.NewError("shop fulfillment state requires reconciliation")
		}
		return nil
	})
	if err != nil {
		return err
	}
	(NotifierService{}).QueueForAccount(order.CustomerAccountID, "shop.service.ready", "Your service is ready", "Your service for order "+order.PublicID+" is ready. Open Customer Portal to retrieve connection links securely.")
	return nil
}

func validShopFulfillmentSnapshot(order model.ShopOrder, snapshot shopProductSnapshot) bool {
	if snapshot.Product.ID != order.ProductID || snapshot.Product.AmountMinor != order.AmountMinor || snapshot.Product.Currency != order.Currency ||
		snapshot.Template.Id != snapshot.Product.TemplateID || len(snapshot.Template.InboundIds) == 0 || len(snapshot.Template.InboundIds) > 32 ||
		snapshot.Template.TotalGB < 0 || snapshot.Template.TotalGB > 1<<60 || snapshot.Template.ExpireDurationDays < 0 || snapshot.Template.ExpireDurationDays > 36500 ||
		snapshot.Template.ActivateBeforeDays < 0 || snapshot.Template.ActivateBeforeDays > 36500 || snapshot.Template.LimitIP < 0 || snapshot.Template.LimitDevice < 0 ||
		len(snapshot.Template.Group) > 128 {
		return false
	}
	seen := make(map[int]struct{}, len(snapshot.Template.InboundIds))
	for _, id := range snapshot.Template.InboundIds {
		if id <= 0 {
			return false
		}
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

func ensureCustomerServiceIntent(order *model.ShopOrder) (*model.CustomerService, error) {
	if order == nil || order.ID <= 0 || order.CustomerAccountID <= 0 || order.PublicID == "" {
		return nil, common.NewError("shop fulfillment intent is invalid")
	}
	db := database.GetDB()
	var row model.CustomerService
	err := db.Where("shop_order_id = ?", order.ID).First(&row).Error
	if err == nil {
		if row.CustomerAccountID != order.CustomerAccountID {
			return nil, common.NewError("shop service ownership requires reconciliation")
		}
		return &row, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	row = model.CustomerService{
		CustomerAccountID: order.CustomerAccountID,
		ClientEmail:       "customer-" + order.PublicID + "@shop.invalid",
		ClientSubID:       "cs_" + random.Seq(30),
		ShopOrderID:       order.ID,
		Status:            customerServiceProvision,
	}
	if err := db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func clientFromShopTemplate(mapping *model.CustomerService, template model.UserTemplate) model.Client {
	client := model.Client{
		Email:       mapping.ClientEmail,
		SubID:       mapping.ClientSubID,
		Enable:      true,
		Security:    "auto",
		TotalGB:     template.TotalGB,
		LimitIP:     template.LimitIP,
		LimitDevice: template.LimitDevice,
		Reset:       template.Reset,
		RenewalMode: template.RenewalMode,
		RenewalDay:  template.RenewalDay,
		Group:       template.Group,
		Comment:     "customer shop service",
	}
	now := time.Now()
	if template.DelayedStart {
		client.ExpiryTime = -int64(template.ExpireDurationDays) * int64(24*time.Hour/time.Millisecond)
		if template.ActivateBeforeDays > 0 {
			client.ActivateBefore = now.Add(time.Duration(template.ActivateBeforeDays) * 24 * time.Hour).UnixMilli()
		}
	} else if template.ExpireDurationDays > 0 {
		client.ExpiryTime = now.Add(time.Duration(template.ExpireDurationDays) * 24 * time.Hour).UnixMilli()
	}
	return client
}

func markShopFulfillmentReconciliation(orderID int) error {
	if orderID <= 0 {
		return common.NewError("invalid shop fulfillment")
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.CustomerService{}).Where("shop_order_id = ? AND status = ?", orderID, customerServiceProvision).Update("status", customerServiceReconciling).Error; err != nil {
			return err
		}
		result := tx.Model(&model.ShopOrder{}).Where("id = ? AND status = ?", orderID, shopOrderFulfilling).Updates(map[string]any{
			"status":                  shopOrderReconciliation,
			"fulfillment_lease_until": int64(0),
			"fulfillment_error":       "provisioning requires operator reconciliation",
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return common.NewError("shop fulfillment claim is unavailable")
		}
		return nil
	})
}

// ShopOrderAdminView is an operator-safe order projection. The immutable
// snapshot and customer session data remain private implementation details.
type ShopOrderAdminView struct {
	ID                  int    `json:"id"`
	PublicID            string `json:"publicId"`
	CustomerAccountID   int    `json:"customerAccountId"`
	CustomerEmail       string `json:"customerEmail"`
	PaymentOrderID      string `json:"paymentOrderId"`
	AmountMinor         int64  `json:"amountMinor"`
	Currency            string `json:"currency"`
	Status              string `json:"status"`
	FulfillmentError    string `json:"fulfillmentError,omitempty"`
	FulfillmentAttempts int    `json:"fulfillmentAttempts"`
	CreatedAt           int64  `json:"createdAt"`
	PaidAt              int64  `json:"paidAt"`
	FulfilledAt         int64  `json:"fulfilledAt"`
}

func (ShopProductService) ListAdminOrders(limit int, onlyIssues bool) ([]ShopOrderAdminView, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := database.GetDB().Table((model.ShopOrder{}).TableName() + " AS so").
		Select("so.id, so.public_id, so.customer_account_id, ca.email AS customer_email, so.payment_order_id, so.amount_minor, so.currency, so.status, so.fulfillment_error, so.fulfillment_attempts, so.created_at, so.paid_at, so.fulfilled_at").
		Joins("JOIN customer_accounts AS ca ON ca.id = so.customer_account_id").Order("so.id DESC").Limit(limit)
	if onlyIssues {
		query = query.Where("so.status IN ?", []string{shopOrderFulfilling, shopOrderReconciliation})
	}
	var rows []ShopOrderAdminView
	return rows, query.Find(&rows).Error
}

func (AddonCatalogService) ListPublishers() ([]model.AddonPublisher, error) {
	var rows []model.AddonPublisher
	return rows, database.GetDB().Order("id ASC").Find(&rows).Error
}

func (AddonCatalogService) SetPublisherEnabled(id int, enabled bool) error {
	if id <= 0 {
		return common.NewError("invalid addon publisher")
	}
	result := database.GetDB().Model(&model.AddonPublisher{}).Where("id = ?", id).Update("enabled", enabled)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return common.NewError("addon publisher not found")
	}
	return nil
}

func (AddonCatalogService) ListReleases() ([]model.AddonRelease, error) {
	var rows []model.AddonRelease
	return rows, database.GetDB().Order("id DESC").Find(&rows).Error
}

func (AddonCatalogService) ListInstallations() ([]model.AddonInstallation, error) {
	var rows []model.AddonInstallation
	return rows, database.GetDB().Order("id DESC").Find(&rows).Error
}

// CustomerReceiptView is a payment receipt, not a tax invoice. It is derived
// solely from immutable shop-order/payment evidence and makes no tax claim.
type CustomerReceiptView struct {
	Number      string `json:"number"`
	OrderID     string `json:"orderId"`
	PaymentID   string `json:"paymentId"`
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
	Gateway     string `json:"gateway"`
	IssuedAt    int64  `json:"issuedAt"`
}

func (ShopProductService) ListCustomerReceipts(accountID int) ([]CustomerReceiptView, error) {
	if accountID <= 0 {
		return nil, common.NewError("invalid customer account")
	}
	var rows []CustomerReceiptView
	err := database.GetDB().Table("shop_orders AS so").Select("so.public_id AS order_id, so.payment_order_id AS payment_id, so.amount_minor, so.currency, po.gateway, so.paid_at AS issued_at").Joins("JOIN payment_orders AS po ON po.order_id = so.payment_order_id").Where("so.customer_account_id = ? AND po.status = ? AND so.paid_at > 0", accountID, "completed").Order("so.id DESC").Find(&rows).Error
	for i := range rows {
		rows[i].Number = "PHX-" + strings.ToUpper(rows[i].OrderID)
	}
	return rows, err
}
