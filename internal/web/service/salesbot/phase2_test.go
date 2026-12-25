package salesbot

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestDiscountCodesValidationAndIsolation(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "phase2-key"}

	disc, final := ComputeDiscount(200000, DiscountTypePercent, 25)
	if disc != 50000 || final != 150000 {
		t.Fatalf("percent math mismatch: disc=%d final=%d", disc, final)
	}
	disc, final = ComputeDiscount(100000, DiscountTypeFixed, 250000)
	if disc != 100000 || final != 0 {
		t.Fatalf("fixed clamp mismatch: disc=%d final=%d", disc, final)
	}

	_, err := svc.CreateDiscount(1, model.SalesDiscountCode{
		Code:           "save20",
		DiscountType:   DiscountTypePercent,
		Value:          20,
		MinOrderAmount: 50000,
		MaxUses:        1,
		ExpiresAt:      time.Now().Add(time.Hour).UnixMilli(),
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("CreateDiscount: %v", err)
	}

	if _, _, err := svc.ValidateAndRedeemDiscount(2, "SAVE20", 100000); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected cross-reseller ErrNotFound, got %v", err)
	}
	if _, _, err := svc.ValidateAndRedeemDiscount(1, "SAVE20", 10000); !errors.Is(err, ErrDiscountMinOrder) {
		t.Fatalf("expected ErrDiscountMinOrder, got %v", err)
	}
	disc, final, err = svc.ValidateAndRedeemDiscount(1, "SAVE20", 100000)
	if err != nil || disc != 20000 || final != 80000 {
		t.Fatalf("ValidateAndRedeemDiscount: disc=%d final=%d err=%v", disc, final, err)
	}
	if _, _, err := svc.ValidateAndRedeemDiscount(1, "SAVE20", 100000); !errors.Is(err, ErrDiscountMaxUses) {
		t.Fatalf("expected ErrDiscountMaxUses on second use, got %v", err)
	}

	_, err = svc.CreateDiscount(1, model.SalesDiscountCode{
		Code:         "OLD",
		DiscountType: DiscountTypeFixed,
		Value:        5000,
		ExpiresAt:    time.Now().Add(-time.Minute).UnixMilli(),
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateDiscount expired: %v", err)
	}
	if _, _, err := svc.ValidateAndRedeemDiscount(1, "OLD", 50000); !errors.Is(err, ErrDiscountExpired) {
		t.Fatalf("expected ErrDiscountExpired, got %v", err)
	}
}

func TestReferralSelfRejectAndFirstPaidOrderIdempotency(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "phase2-key"}

	_, err := svc.SaveConfig(1, SaveConfigInput{
		Enabled:             true,
		ReferralBonusAmount: 25000,
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	referrer, err := svc.GetOrCreateCustomer(1, 1001, "ref_user")
	if err != nil || referrer.ReferralCode == "" {
		t.Fatalf("GetOrCreateCustomer referrer: %+v err=%v", referrer, err)
	}
	buyer, err := svc.GetOrCreateCustomer(1, 1002, "buyer_user")
	if err != nil {
		t.Fatalf("GetOrCreateCustomer buyer: %v", err)
	}

	if err := svc.BindReferral(1, referrer.Id, referrer.ReferralCode); !errors.Is(err, ErrSelfReferral) {
		t.Fatalf("expected ErrSelfReferral, got %v", err)
	}
	if err := svc.BindReferral(1, buyer.Id, referrer.ReferralCode); err != nil {
		t.Fatalf("BindReferral: %v", err)
	}
	if err := svc.BindReferral(1, buyer.Id, referrer.ReferralCode); !errors.Is(err, ErrReferralAlreadySet) {
		t.Fatalf("expected ErrReferralAlreadySet, got %v", err)
	}

	order1, err := svc.CreateOrder(1, buyer.Id, 0, OrderTypePurchase, 100000, "first paid order")
	if err != nil {
		t.Fatalf("CreateOrder 1: %v", err)
	}
	if _, err := svc.ApproveOrder(1, order1.Id, "ok"); err != nil {
		t.Fatalf("ApproveOrder 1: %v", err)
	}
	order2, err := svc.CreateOrder(1, buyer.Id, 0, OrderTypePurchase, 100000, "second paid order")
	if err != nil {
		t.Fatalf("CreateOrder 2: %v", err)
	}
	if _, err := svc.ApproveOrder(1, order2.Id, "ok"); err != nil {
		t.Fatalf("ApproveOrder 2: %v", err)
	}

	customers, err := svc.ListCustomers(1)
	if err != nil {
		t.Fatalf("ListCustomers: %v", err)
	}
	var refAfter *model.SalesCustomer
	for i := range customers {
		if customers[i].Id == referrer.Id {
			refAfter = &customers[i]
		}
	}
	if refAfter == nil || refAfter.WalletBalance != 25000 {
		t.Fatalf("expected referrer wallet 25000 (rewarded once), got %+v", refAfter)
	}
}

func TestBroadcastLifecycleAndCancellation(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "phase2-key"}

	_, _ = svc.GetOrCreateCustomer(1, 2001, "u1")
	_, _ = svc.GetOrCreateCustomer(1, 2002, "u2")

	b1, err := svc.CreateBroadcast(1, "hello subscribers", 0)
	if err != nil {
		t.Fatalf("CreateBroadcast: %v", err)
	}
	if _, err := svc.CancelBroadcast(1, b1.Id); err != nil {
		t.Fatalf("CancelBroadcast: %v", err)
	}
	if _, err := svc.CancelBroadcast(1, b1.Id); !errors.Is(err, ErrBroadcastState) {
		t.Fatalf("expected ErrBroadcastState on double cancel, got %v", err)
	}

	b2, err := svc.CreateBroadcast(1, "maintenance notice", 0)
	if err != nil {
		t.Fatalf("CreateBroadcast b2: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	res, err := svc.SendBroadcast(ctx, 1, b2.Id, 0, func(_ context.Context, _ int64, _ string) error {
		cancel()
		return nil
	})
	if err != nil {
		t.Fatalf("SendBroadcast: %v", err)
	}
	if res.Status != BroadcastStatusCancelled || res.SentCount != 1 {
		t.Fatalf("expected cancelled after 1 send, got status=%s sent=%d", res.Status, res.SentCount)
	}
}

func TestPaymentHMACAndWebhookIdempotency(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "phase2-key"}

	payload := []byte(`{"orderId":1,"paid":true}`)
	sig := ComputeHMACSignature(payload, "top-secret")
	if !VerifyHMACSignature(payload, sig, "top-secret") {
		t.Fatal("expected valid HMAC signature")
	}
	if !VerifyHMACSignature(payload, "sha256="+sig, "top-secret") {
		t.Fatal("expected valid sha256= prefixed HMAC signature")
	}
	if VerifyHMACSignature(payload, sig, "wrong-secret") {
		t.Fatal("expected invalid HMAC with wrong secret")
	}

	cust, err := svc.GetOrCreateCustomer(1, 3001, "payer")
	if err != nil {
		t.Fatalf("GetOrCreateCustomer: %v", err)
	}
	order, err := svc.CreateOrder(1, cust.Id, 0, OrderTypeWalletTopup, 50000, "webhook topup")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	ev := WebhookEvent{Provider: "mockpay", EventID: "evt-123", OrderID: order.Id, Paid: true}
	if _, err := svc.SettlePaymentWebhook(1, ev); err != nil {
		t.Fatalf("SettlePaymentWebhook first: %v", err)
	}
	if _, err := svc.SettlePaymentWebhook(1, ev); !errors.Is(err, ErrDuplicateWebhook) {
		t.Fatalf("expected ErrDuplicateWebhook on duplicate event, got %v", err)
	}
	customers, err := svc.ListCustomers(1)
	if err != nil || len(customers) != 1 || customers[0].WalletBalance != 50000 {
		t.Fatalf("expected single wallet credit 50000, got %+v err=%v", customers, err)
	}
}

func TestBaleAdapterRedactionAndServiceReuse(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "phase2-key"}

	const secretTok = "999999:bale-secret-token"
	cfg, err := svc.SaveConfig(1, SaveConfigInput{
		BaleEnabled:     true,
		BaleBotToken:    secretTok,
		BaleAdminChatID: 77777,
	})
	if err != nil {
		t.Fatalf("SaveConfig bale: %v", err)
	}
	if !cfg.BaleBotTokenSet {
		t.Fatal("expected BaleBotTokenSet=true")
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal cfg: %v", err)
	}
	if strings.Contains(string(encoded), secretTok) {
		t.Fatal("Bale bot token leaked in JSON response")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	adapter := NewBaleSalesAdapter(svc, 1, secretTok, srv.URL)
	if err := adapter.SendMessage(context.Background(), 77777, "hello bale"); err != nil {
		t.Fatalf("BaleAdapter SendMessage: %v", err)
	}
	if _, err := svc.CreatePlan(1, model.SalesPlan{Name: "Bale Plan", Price: 10000, DurationDays: 30, Enabled: true}); err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}
	plans, err := adapter.ListPlans(true)
	if err != nil || len(plans) != 1 || plans[0].Name != "Bale Plan" {
		t.Fatalf("BaleAdapter ListPlans mismatch: %+v err=%v", plans, err)
	}
}
