package salesbot

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func initTestDB(t *testing.T) {
	t.Helper()
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	if err := database.InitDB(filepath.Join(dbDir, "x-ui.db")); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

func TestBotTokenEncryptionAndRedaction(t *testing.T) {
	const raw = "123456:ABC-DEF-test-token"
	enc, err := EncryptBotToken(raw, "key-alpha")
	if err != nil {
		t.Fatalf("EncryptBotToken: %v", err)
	}
	if enc == "" || enc == raw || strings.Contains(enc, raw) {
		t.Fatalf("encrypted token must not contain plaintext: %q", enc)
	}
	dec, err := DecryptBotToken(enc, "key-alpha")
	if err != nil || dec != raw {
		t.Fatalf("DecryptBotToken: got %q err=%v", dec, err)
	}
	if _, err := DecryptBotToken(enc, "key-wrong"); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}
	if got := RedactBotToken("err calling "+raw, raw); strings.Contains(got, raw) {
		t.Fatalf("RedactBotToken leaked token: %q", got)
	}
}

func TestSalesBotTenantIsolation(t *testing.T) {
	initTestDB(t)
	svc := SalesBotService{KeyOverride: "unit-test-key"}

	cfgA, err := svc.SaveConfig(1, SaveConfigInput{Enabled: true, BotToken: "111:secret-a", FreeTrialEnabled: true})
	if err != nil || !cfgA.BotTokenSet {
		t.Fatalf("SaveConfig A: cfg=%+v err=%v", cfgA, err)
	}
	planA, err := svc.CreatePlan(1, model.SalesPlan{Name: "Plan A", Price: 100000, DurationDays: 30, TrafficGB: 50, Enabled: true})
	if err != nil {
		t.Fatalf("CreatePlan A: %v", err)
	}
	custA, err := svc.GetOrCreateCustomer(1, 9001, "alice")
	if err != nil {
		t.Fatalf("GetOrCreateCustomer A: %v", err)
	}
	orderA, err := svc.CreateOrder(1, custA.Id, planA.Id, OrderTypePurchase, planA.Price, "order a")
	if err != nil {
		t.Fatalf("CreateOrder A: %v", err)
	}

	if plansB, err := svc.ListPlans(2, false); err != nil || len(plansB) != 0 {
		t.Fatalf("Reseller B saw Reseller A plans: %+v (%v)", plansB, err)
	}
	if _, err := svc.UpdatePlan(2, planA.Id, model.SalesPlan{Name: "Hijack", Price: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Reseller B updated Reseller A plan: %v", err)
	}
	if err := svc.DeletePlan(2, planA.Id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Reseller B deleted Reseller A plan: %v", err)
	}
	if _, _, err := svc.AdjustWallet(2, custA.Id, 500, "hijack", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Reseller B adjusted Reseller A wallet: %v", err)
	}
	if _, err := svc.ApproveOrder(2, orderA.Id, "hijack"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Reseller B approved Reseller A order: %v", err)
	}
	if ordersB, err := svc.ListOrders(2, ""); err != nil || len(ordersB) != 0 {
		t.Fatalf("Reseller B saw Reseller A orders: %+v (%v)", ordersB, err)
	}
}

func TestSalesBotFreeTrialAtomicSingleClaim(t *testing.T) {
	initTestDB(t)
	svc := SalesBotService{}

	if _, _, err := svc.ClaimFreeTrial(10, 777, "bob"); !errors.Is(err, ErrTrialDisabled) {
		t.Fatalf("expected ErrTrialDisabled when not configured, got %v", err)
	}
	if _, err := svc.SaveConfig(10, SaveConfigInput{FreeTrialEnabled: true, TrialTrafficGB: 2, TrialDurationHours: 24, TrialDeviceLimit: 1}); err != nil {
		t.Fatalf("SaveConfig 10: %v", err)
	}
	if _, err := svc.SaveConfig(20, SaveConfigInput{FreeTrialEnabled: true, TrialTrafficGB: 1, TrialDurationHours: 12, TrialDeviceLimit: 1}); err != nil {
		t.Fatalf("SaveConfig 20: %v", err)
	}
	order, cust, err := svc.ClaimFreeTrial(10, 777, "bob")
	if err != nil || !cust.TrialClaimed || order.Type != OrderTypeTrial {
		t.Fatalf("first trial claim failed: order=%+v cust=%+v err=%v", order, cust, err)
	}
	if _, _, err := svc.ClaimFreeTrial(10, 777, "bob"); !errors.Is(err, ErrTrialAlreadyClaimed) {
		t.Fatalf("second trial claim on same reseller must fail, got %v", err)
	}
	if _, _, err := svc.ClaimFreeTrial(20, 777, "bob"); err != nil {
		t.Fatalf("same tg user must be able to claim trial on another reseller, got %v", err)
	}
}

func TestSalesBotOrderStateMachineAndWalletLedger(t *testing.T) {
	initTestDB(t)
	svc := SalesBotService{}

	cust, err := svc.GetOrCreateCustomer(5, 888, "carol")
	if err != nil {
		t.Fatalf("GetOrCreateCustomer: %v", err)
	}
	order, err := svc.CreateOrder(5, cust.Id, 0, OrderTypeWalletTopup, 250000, "card topup")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if _, err := svc.SubmitReceipt(5, order.Id, "tg-file-123"); err != nil {
		t.Fatalf("SubmitReceipt: %v", err)
	}
	if _, err := svc.ApproveOrder(5, order.Id, "ok"); err != nil {
		t.Fatalf("ApproveOrder: %v", err)
	}
	if _, err := svc.ApproveOrder(5, order.Id, "double"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("double approval must fail with ErrInvalidTransition, got %v", err)
	}
	if _, _, err := svc.AdjustWallet(5, cust.Id, -300000, "overdraft", 0); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("overdraft must fail with ErrInsufficientBalance, got %v", err)
	}
	updated, tx, err := svc.AdjustWallet(5, cust.Id, -50000, "plan purchase", 0)
	if err != nil || updated.WalletBalance != 200000 || tx.BalanceAfter != 200000 {
		t.Fatalf("AdjustWallet debit: cust=%+v tx=%+v err=%v", updated, tx, err)
	}
	stats, err := svc.GetStats(5)
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.TotalOrders != 1 || stats.ApprovedOrders != 1 || stats.ApprovedRevenue != 250000 || stats.ActiveCustomers != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
