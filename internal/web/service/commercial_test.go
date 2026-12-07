package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func initCommercialTestDB(t *testing.T) {
	t.Helper()
	if err := database.InitDB(filepath.Join(t.TempDir(), "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

func TestCustomerPortalAccountSessionsAreOpaqueAndRevocable(t *testing.T) {
	initCommercialTestDB(t)
	svc := CustomerPortalService{}
	account, err := svc.Register("Customer@example.test", "correct horse battery staple")
	if err != nil || account.Email != "customer@example.test" || account.PasswordHash == "correct horse battery staple" {
		t.Fatalf("Register = %+v, %v", account, err)
	}
	if _, _, err := svc.Authenticate(account.Email, "incorrect password", "192.0.2.1", "test"); err == nil {
		t.Fatal("incorrect password was accepted")
	}
	got, credentials, err := svc.Authenticate(account.Email, "correct horse battery staple", "192.0.2.1", "test")
	if err != nil || got.ID != account.ID || credentials.Token == "" || credentials.CSRF == "" {
		t.Fatalf("Authenticate = %+v, %+v, %v", got, credentials, err)
	}
	lookup, session, err := svc.LookupSession(credentials.Token)
	if err != nil || lookup == nil || session == nil || !svc.VerifyCSRF(session, credentials.CSRF) || svc.VerifyCSRF(session, "wrong") {
		t.Fatalf("LookupSession = %+v, %+v, %v", lookup, session, err)
	}
	svc.Logout(credentials.Token)
	if account, session, _ := svc.LookupSession(credentials.Token); account != nil || session != nil {
		t.Fatalf("logged out token remained valid: %+v %+v", account, session)
	}
}

func TestShopCatalogRequiresReviewedTemplateAndFixedPrice(t *testing.T) {
	initCommercialTestDB(t)
	template := model.UserTemplate{Name: "shop template", InboundIds: []int{1}}
	if err := database.GetDB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	created, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "starter-30", Name: "Starter", TemplateID: template.Id, Currency: "usd", AmountMinor: 1299, Active: true})
	if err != nil || created.Currency != "USD" || created.AmountMinor != 1299 {
		t.Fatalf("Create product = %+v, %v", created, err)
	}
	if _, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "bad", Name: "Bad", TemplateID: template.Id, Currency: "USD", AmountMinor: 0}); err == nil {
		t.Fatal("zero price product was accepted")
	}
	catalog, err := (ShopProductService{}).Catalog(true)
	if err != nil || len(catalog) != 1 || catalog[0].Slug != "starter-30" {
		t.Fatalf("Catalog = %+v, %v", catalog, err)
	}
}

func TestNotifierPersistsOnlyEncryptedEndpointAndVerifiedQueue(t *testing.T) {
	initCommercialTestDB(t)
	account, err := (CustomerPortalService{}).Register("notify@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := (NotifierService{}).AddEndpoint(account.ID, "email", "notify@example.test")
	if err != nil || endpoint.ID == 0 || endpoint.Enabled || endpoint.VerificationExpiresAt == 0 {
		t.Fatalf("AddEndpoint = %+v, %v", endpoint, err)
	}
	var persisted model.NotificationEndpoint
	if err := database.GetDB().First(&persisted, endpoint.ID).Error; err != nil || persisted.AddressEncrypted == "notify@example.test" || persisted.AddressHash == "" {
		t.Fatalf("endpoint was not encrypted = %+v, %v", persisted, err)
	}
	if _, err := (NotifierService{}).Queue(endpoint.ID, "order.paid", "Paid", "Your order has been paid."); err == nil {
		t.Fatal("unverified endpoint queued a delivery")
	}
	if err := database.GetDB().Model(&persisted).Updates(map[string]any{"enabled": true, "verified_at": time.Now().UnixMilli()}).Error; err != nil {
		t.Fatal(err)
	}
	delivery, err := (NotifierService{}).Queue(endpoint.ID, "order.paid", "Paid", "Your order has been paid.")
	if err != nil || delivery.Status != "pending" {
		t.Fatalf("Queue = %+v, %v", delivery, err)
	}
}

func TestCuratedAddonRequiresApprovedPublisherAndValidSignature(t *testing.T) {
	initCommercialTestDB(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	svc := AddonCatalogService{}
	publisher, err := svc.AddPublisher("phoenix-labs", "PHOENIX Labs", base64.RawStdEncoding.EncodeToString(public))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"key":"portal-theme","version":"1.0.0","title":"Portal Theme","capabilities":["customer-portal-widget"]}`
	canonical, _, err := canonicalAddonManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	signature := base64.RawStdEncoding.EncodeToString(ed25519.Sign(private, canonical))
	if _, err := svc.Publish(publisher.ID, manifest, signature); err == nil {
		t.Fatal("unapproved publisher could publish")
	}
	if err := database.GetDB().Model(publisher).Update("enabled", true).Error; err != nil {
		t.Fatal(err)
	}
	release, err := svc.Publish(publisher.ID, manifest, signature)
	if err != nil || release.Digest == "" {
		t.Fatalf("Publish = %+v, %v", release, err)
	}
	installed, err := svc.SetInstallation(release.ID, true)
	if err != nil || installed.Status != "enabled" {
		t.Fatalf("SetInstallation = %+v, %v", installed, err)
	}
}

func TestShopOrderSnapshotsPriceAndOnlyListsOwnerOrders(t *testing.T) {
	initCommercialTestDB(t)
	template := model.UserTemplate{Name: "shop order template", InboundIds: []int{1}}
	if err := database.GetDB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	product, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "private-plan", Name: "Private plan", TemplateID: template.Id, Currency: "USD", AmountMinor: 1299, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := (CustomerPortalService{}).Register("owner@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	other, err := (CustomerPortalService{}).Register("other@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	order, err := (ShopProductService{}).CreateOrder(owner.ID, product.ID)
	if err != nil || order.AmountMinor != 1299 || order.PaymentID == "" || order.OrderID == "" || order.Status != "pending_payment" {
		t.Fatalf("CreateOrder = %+v, %v", order, err)
	}
	// Changing the product price later is not allowed to mutate the pending order.
	if err := database.GetDB().Model(product).Update("amount_minor", 9999).Error; err != nil {
		t.Fatal(err)
	}
	ownerOrders, err := (ShopProductService{}).ListOrders(owner.ID, 10)
	if err != nil || len(ownerOrders) != 1 || ownerOrders[0].AmountMinor != 1299 {
		t.Fatalf("owner orders = %+v, %v", ownerOrders, err)
	}
	otherOrders, err := (ShopProductService{}).ListOrders(other.ID, 10)
	if err != nil || len(otherOrders) != 0 {
		t.Fatalf("other orders = %+v, %v", otherOrders, err)
	}
}

func TestShopPaymentIsAmountBoundAndIdempotent(t *testing.T) {
	initCommercialTestDB(t)
	template := model.UserTemplate{Name: "payment template", InboundIds: []int{1}}
	if err := database.GetDB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	product, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "payment-plan", Name: "Payment", TemplateID: template.Id, Currency: "USD", AmountMinor: 1299, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	account, err := (CustomerPortalService{}).Register("payment@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	order, err := (ShopProductService{}).CreateOrder(account.ID, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Amount: 12.98}); err == nil {
		t.Fatal("mismatched payment amount accepted")
	}
	paid, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Gateway: "test", Amount: 12.99})
	if err != nil || paid.Status != "completed" {
		t.Fatalf("ProcessPayment = %+v, %v", paid, err)
	}
	if _, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Amount: 12.99}); err != nil {
		t.Fatalf("idempotent callback failed: %v", err)
	}
	orders, err := (ShopProductService{}).ListOrders(account.ID, 10)
	if err != nil || len(orders) != 1 || orders[0].Status != "paid_pending_fulfillment" {
		t.Fatalf("orders = %+v, %v", orders, err)
	}
}

func TestShopFulfillmentClaimsOnceCreatesOwnedService(t *testing.T) {
	initCommercialTestDB(t)
	db := database.GetDB()
	inbound := &model.Inbound{Tag: "shop-fulfillment", Enable: true, Port: 24443, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	template := model.UserTemplate{Name: "fulfillment template", InboundIds: []int{inbound.Id}, TotalGB: 10 * 1024 * 1024 * 1024, ExpireDurationDays: 30}
	if err := db.Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	product, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "fulfillment-plan", Name: "Fulfillment", TemplateID: template.Id, Currency: "USD", AmountMinor: 1299, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := (CustomerPortalService{}).Register("fulfillment@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	other, err := (CustomerPortalService{}).Register("not-owner@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	order, err := (ShopProductService{}).CreateOrder(owner.ID, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Amount: 12.99}); err != nil {
		t.Fatal(err)
	}
	if err := (ShopProductService{}).ProcessDueFulfillments(10); err != nil {
		t.Fatal(err)
	}
	var persisted model.ShopOrder
	if err := db.Where("public_id = ?", order.OrderID).First(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.Status != "fulfilled" || persisted.FulfilledAt == 0 || persisted.FulfillmentAttempts != 1 {
		t.Fatalf("fulfilled order = %+v", persisted)
	}
	var serviceRow model.CustomerService
	if err := db.Where("shop_order_id = ?", persisted.ID).First(&serviceRow).Error; err != nil {
		t.Fatal(err)
	}
	if serviceRow.Status != customerServiceActive || serviceRow.ClientSubID == "" {
		t.Fatalf("customer service = %+v", serviceRow)
	}
	var client model.ClientRecord
	if err := db.Where("email = ? AND sub_id = ?", serviceRow.ClientEmail, serviceRow.ClientSubID).First(&client).Error; err != nil {
		t.Fatalf("provisioned client missing: %v", err)
	}
	services, err := (ShopProductService{}).ListCustomerServices(owner.ID)
	if err != nil || len(services) != 1 || services[0].ID != serviceRow.ID || services[0].OrderID != order.OrderID {
		t.Fatalf("owner services = %+v, %v", services, err)
	}
	otherServices, err := (ShopProductService{}).ListCustomerServices(other.ID)
	if err != nil || len(otherServices) != 0 {
		t.Fatalf("other services = %+v, %v", otherServices, err)
	}
	if err := (ShopProductService{}).ProcessDueFulfillments(10); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.CustomerService{}).Where("shop_order_id = ?", persisted.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("service replay count = %d, %v", count, err)
	}
}

func TestShopFulfillmentRequiresReconciliationOnProvisioningFailure(t *testing.T) {
	initCommercialTestDB(t)
	template := model.UserTemplate{Name: "unavailable fulfillment template", InboundIds: []int{999999}}
	if err := database.GetDB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	product, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "unavailable-plan", Name: "Unavailable", TemplateID: template.Id, Currency: "USD", AmountMinor: 1299, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := (CustomerPortalService{}).Register("unavailable@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	order, err := (ShopProductService{}).CreateOrder(owner.ID, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Amount: 12.99}); err != nil {
		t.Fatal(err)
	}
	if err := (ShopProductService{}).ProcessDueFulfillments(10); err != nil {
		t.Fatal(err)
	}
	var persisted model.ShopOrder
	if err := database.GetDB().Where("public_id = ?", order.OrderID).First(&persisted).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.Status != shopOrderReconciliation || persisted.FulfillmentError == "" || persisted.FulfillmentAttempts != 1 {
		t.Fatalf("failed fulfillment = %+v", persisted)
	}
	var mapped model.CustomerService
	if err := database.GetDB().Where("shop_order_id = ?", persisted.ID).First(&mapped).Error; err != nil {
		t.Fatal(err)
	}
	if mapped.Status != customerServiceReconciling {
		t.Fatalf("failure mapping = %+v", mapped)
	}
}

func TestNotifierVerifiesEndpointAndDeliversDurably(t *testing.T) {
	initCommercialTestDB(t)
	account, err := (CustomerPortalService{}).Register("delivery@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := (NotifierService{}).AddEndpoint(account.ID, "email", "delivery@example.test")
	if err != nil {
		t.Fatal(err)
	}
	var verification model.NotificationDelivery
	if err := database.GetDB().Where("endpoint_id = ? AND event = ?", endpoint.ID, "endpoint.verify").First(&verification).Error; err != nil {
		t.Fatal(err)
	}
	plain, err := decryptPanelSecret("notification-delivery-v1", verification.Body)
	if err != nil || len(plain) < 6 {
		t.Fatalf("verification payload = %q, %v", plain, err)
	}
	parts := strings.Fields(plain)
	if len(parts) < 6 {
		t.Fatalf("verification payload words = %q", plain)
	}
	code := strings.TrimSuffix(parts[5], ".")
	if err := (NotifierService{}).VerifyEndpoint(account.ID, endpoint.ID, code); err != nil {
		t.Fatalf("VerifyEndpoint: %v", err)
	}
	if err := database.GetDB().Delete(&verification).Error; err != nil {
		t.Fatal(err)
	}
	configBytes, _ := json.Marshal(NotificationProviderConfig{Enabled: true, EmailFrom: "sender@example.test", SMTPHost: "1.1.1.1", SMTPPort: 465})
	configEncrypted, err := encryptPanelSecret("notification-provider-v1", string(configBytes))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.NotificationProvider{Channel: "email", Enabled: true, ConfigEncrypted: configEncrypted}).Error; err != nil {
		t.Fatal(err)
	}
	delivery, err := (NotifierService{}).Queue(endpoint.ID, "shop.order.paid", "Order paid", "Your order has been paid.")
	if err != nil {
		t.Fatal(err)
	}
	previous := notificationSender
	calls := 0
	notificationSender = func(_ context.Context, channel string, _ *NotificationProviderConfig, address, subject, body string, id int) error {
		calls++
		if channel != "email" || address != "delivery@example.test" || subject != "Order paid" || body != "Your order has been paid." || id != delivery.ID {
			t.Fatalf("delivery args %q %q %q %q %d", channel, address, subject, body, id)
		}
		return nil
	}
	t.Cleanup(func() { notificationSender = previous })
	if err := (NotifierService{}).ProcessDue(10); err != nil {
		t.Fatal(err)
	}
	var persisted model.NotificationDelivery
	if err := database.GetDB().First(&persisted, delivery.ID).Error; err != nil {
		t.Fatal(err)
	}
	if calls != 1 || persisted.Status != "delivered" || persisted.DeliveredAt == 0 || persisted.Body == "Your order has been paid." {
		t.Fatalf("delivery = %+v calls=%d", persisted, calls)
	}
}

func TestNotifierRetriesProviderFailureWithoutLeakingProviderError(t *testing.T) {
	initCommercialTestDB(t)
	account, err := (CustomerPortalService{}).Register("retry@example.test", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	addressEncrypted, err := encryptPanelSecret("notification-endpoint-v1", "retry@example.test")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := &model.NotificationEndpoint{CustomerAccountID: account.ID, Channel: "email", AddressEncrypted: addressEncrypted, AddressHash: notificationAddressHash("email", "retry@example.test"), Enabled: true, VerifiedAt: time.Now().UnixMilli()}
	if err := database.GetDB().Create(endpoint).Error; err != nil {
		t.Fatal(err)
	}
	configBytes, _ := json.Marshal(NotificationProviderConfig{Enabled: true, EmailFrom: "sender@example.test", SMTPHost: "1.1.1.1", SMTPPort: 465})
	configEncrypted, err := encryptPanelSecret("notification-provider-v1", string(configBytes))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.NotificationProvider{Channel: "email", Enabled: true, ConfigEncrypted: configEncrypted}).Error; err != nil {
		t.Fatal(err)
	}
	delivery, err := (NotifierService{}).Queue(endpoint.ID, "shop.order.paid", "Order paid", "Body")
	if err != nil {
		t.Fatal(err)
	}
	previous := notificationSender
	notificationSender = func(context.Context, string, *NotificationProviderConfig, string, string, string, int) error {
		return errors.New("provider token secret must not appear")
	}
	t.Cleanup(func() { notificationSender = previous })
	if err := (NotifierService{}).ProcessDue(10); err != nil {
		t.Fatal(err)
	}
	var persisted model.NotificationDelivery
	if err := database.GetDB().First(&persisted, delivery.ID).Error; err != nil {
		t.Fatal(err)
	}
	if persisted.Status != "retry" || persisted.Attempts != 1 || persisted.LastError != "notification provider delivery failed" || persisted.NextAttemptAt <= time.Now().UnixMilli() {
		t.Fatalf("retry = %+v", persisted)
	}
}

func TestCustomerSupportIsOwnerScopedAndNotifiesOnAdminReply(t *testing.T) {
	initCommercialTestDB(t)
	owner, _ := (CustomerPortalService{}).Register("support-owner@example.test", "correct horse battery staple")
	other, _ := (CustomerPortalService{}).Register("support-other@example.test", "correct horse battery staple")
	svc := CustomerSupportService{}
	thread, err := svc.Create(owner.ID, "Need help", "Please help with my service.")
	if err != nil || len(thread.Messages) != 1 {
		t.Fatalf("Create = %+v, %v", thread, err)
	}
	if _, err := svc.Get(other.ID, thread.Ticket.ID); err == nil {
		t.Fatal("other customer read support ticket")
	}
	if _, err := svc.ReplyCustomer(other.ID, thread.Ticket.ID, "steal"); err == nil {
		t.Fatal("other customer replied to support ticket")
	}
	adminThread, err := svc.GetAdmin(thread.Ticket.ID)
	if err != nil || adminThread.Ticket.CustomerAccountID != owner.ID || len(adminThread.Messages) != 1 {
		t.Fatalf("GetAdmin = %+v, %v", adminThread, err)
	}
	if _, err := svc.ReplyAdmin(thread.Ticket.ID, "We are looking into it."); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(owner.ID, thread.Ticket.ID)
	if err != nil || got.Ticket.Status != "answered" || len(got.Messages) != 2 || got.Messages[1].SenderRole != "admin" {
		t.Fatalf("thread = %+v, %v", got, err)
	}
	if err := svc.CloseAdmin(thread.Ticket.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReplyCustomer(owner.ID, thread.Ticket.ID, "again"); err == nil {
		t.Fatal("closed ticket accepted customer reply")
	}
}

func TestCustomerReceiptsArePaymentAndOwnerScoped(t *testing.T) {
	initCommercialTestDB(t)
	template := model.UserTemplate{Name: "receipt template", InboundIds: []int{1}}
	if err := database.GetDB().Create(&template).Error; err != nil {
		t.Fatal(err)
	}
	product, err := (ShopProductService{}).Create(&model.ShopProduct{Slug: "receipt-plan", Name: "Receipt", TemplateID: template.Id, Currency: "USD", AmountMinor: 1299, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := (CustomerPortalService{}).Register("receipt@example.test", "correct horse battery staple")
	other, _ := (CustomerPortalService{}).Register("receipt-other@example.test", "correct horse battery staple")
	order, err := (ShopProductService{}).CreateOrder(owner.ID, product.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (ShopProductService{}).ProcessPayment(PaymentWebhookPayload{OrderId: order.PaymentID, Gateway: "test", Amount: 12.99}); err != nil {
		t.Fatal(err)
	}
	receipts, err := (ShopProductService{}).ListCustomerReceipts(owner.ID)
	if err != nil || len(receipts) != 1 || receipts[0].OrderID != order.OrderID || receipts[0].Number == "" || receipts[0].Gateway != "test" {
		t.Fatalf("receipts = %+v, %v", receipts, err)
	}
	otherReceipts, err := (ShopProductService{}).ListCustomerReceipts(other.ID)
	if err != nil || len(otherReceipts) != 0 {
		t.Fatalf("other receipts = %+v, %v", otherReceipts, err)
	}
}
