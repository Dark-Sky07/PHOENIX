package salesbot

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestRetentionWarningsRenewalTopupAndMyServices(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "v65-test-key"}

	_, err := svc.SaveConfig(1, SaveConfigInput{
		Enabled:                true,
		ExtraTrafficPricePerGB: 5000,
		ExtraDayPrice:          2000,
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	cust, err := svc.GetOrCreateCustomer(1, 4001, "buyer")
	if err != nil {
		t.Fatalf("GetOrCreateCustomer: %v", err)
	}
	if _, _, err := svc.AdjustWallet(1, cust.Id, 200000, "initial", 0); err != nil {
		t.Fatalf("AdjustWallet: %v", err)
	}
	plan, err := svc.CreatePlan(1, model.SalesPlan{Name: "Gold", Price: 100000, DurationDays: 30, TrafficGB: 50, Enabled: true})
	if err != nil {
		t.Fatalf("CreatePlan: %v", err)
	}

	if !svc.ShouldSendWarning(1, cust.Id, "u1", WarningKindExpiry, "48h") {
		t.Fatal("expected warning allowed before mark")
	}
	if err := svc.MarkWarningSent(1, cust.Id, "u1", WarningKindExpiry, "48h"); err != nil {
		t.Fatalf("MarkWarningSent: %v", err)
	}
	if svc.ShouldSendWarning(1, cust.Id, "u1", WarningKindExpiry, "48h") {
		t.Fatal("expected warning deduplicated after mark")
	}

	renew, err := svc.CreateRenewalOrder(1, cust.Id, plan.Id, "u1", true)
	if err != nil || renew.Status != OrderStatusApproved {
		t.Fatalf("CreateRenewalOrder: %+v err=%v", renew, err)
	}
	topup, err := svc.CreateTopupOrder(1, cust.Id, "u1", 10, 5, true)
	if err != nil || topup.Amount != 60000 || topup.Status != OrderStatusApproved {
		t.Fatalf("CreateTopupOrder: %+v err=%v", topup, err)
	}

	services, err := svc.GetMyServices(1, cust.Id, "https://sub.example.com")
	if err != nil || len(services) != 2 {
		t.Fatalf("GetMyServices: len=%d err=%v", len(services), err)
	}
	if services[0].SubscriptionURL != "https://sub.example.com/sub/u1" {
		t.Fatalf("unexpected subURL: %s", services[0].SubscriptionURL)
	}
}

func TestConfigSecretRedactionAndSupportAndTemplates(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "v65-test-key"}

	const (
		zpMerchant = "merchant-secret-123"
		cryptoKey  = "crypto-" + "test-value"
		cryptoIPN  = "crypto-ipn-secret-789"
	)
	cfg, err := svc.SaveConfig(1, SaveConfigInput{
		Enabled:            true,
		ZarinpalEnabled:    true,
		ZarinpalMerchantID: zpMerchant,
		ZarinpalSandbox:    true,
		CryptoEnabled:      true,
		CryptoAPIKey:       cryptoKey,
		CryptoIPNSecret:    cryptoIPN,
		ForceJoinEnabled:   true,
		ForceJoinChannel:   "@phoenix_channel",
		SupportEnabled:     true,
		CardNumber:         "6037-9971-0000-0000",
		CardHolderName:     "Test Holder",
	})
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if !cfg.ZarinpalMerchantIDSet || !cfg.CryptoAPIKeySet || !cfg.CryptoIPNSecretSet {
		t.Fatalf("expected *Set flags true: %+v", cfg)
	}
	raw, _ := json.Marshal(cfg)
	for _, secret := range []string{zpMerchant, cryptoKey, cryptoIPN} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret leaked in JSON: %s", secret)
		}
	}

	if err := CheckChannelJoinGate(cfg, false); !errors.Is(err, ErrChannelJoinRequired) {
		t.Fatalf("expected ErrChannelJoinRequired, got %v", err)
	}
	if err := CheckChannelJoinGate(cfg, true); err != nil {
		t.Fatalf("expected nil when member, got %v", err)
	}
	if RenderTemplate(cfg, "welcome") == "" || RenderTemplate(cfg, "rules") == "" || RenderTemplate(cfg, "footer") == "" {
		t.Fatal("expected non-empty default templates")
	}

	cust, _ := svc.GetOrCreateCustomer(1, 5001, "asker")
	tk, err := svc.CreateSupportTicket(1, cust.Id, "help", "cannot connect")
	if err != nil {
		t.Fatalf("CreateSupportTicket: %v", err)
	}
	if _, err := svc.ReplySupportTicket(2, tk.Id, "cross-tenant", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected cross-tenant ErrNotFound, got %v", err)
	}
	answered, err := svc.ReplySupportTicket(1, tk.Id, "please refresh sub", false)
	if err != nil || answered.Status != TicketStatusAnswered {
		t.Fatalf("ReplySupportTicket: %+v err=%v", answered, err)
	}
}

func TestFinancialReportAndWalletLedger(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "v65-test-key"}

	cust, _ := svc.GetOrCreateCustomer(1, 6001, "payer")
	_, _, _ = svc.AdjustWallet(1, cust.Id, 100000, "deposit", 0)
	plan, _ := svc.CreatePlan(1, model.SalesPlan{Name: "Silver", Price: 50000, DurationDays: 30, Enabled: true})
	o, _ := svc.CreateOrder(1, cust.Id, plan.Id, OrderTypePurchase, 50000, "test")
	if _, err := svc.ApproveOrder(1, o.Id, "ok"); err != nil {
		t.Fatalf("ApproveOrder: %v", err)
	}

	rep, err := svc.GetFinancialReport(1)
	if err != nil {
		t.Fatalf("GetFinancialReport: %v", err)
	}
	if rep.TotalOrders != 1 || rep.TotalRevenue != 50000 || rep.DailyOrders != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	ledger, err := svc.ListWalletLedger(1, cust.Id, 1, 10)
	if err != nil || ledger.Total != 1 || len(ledger.Items) != 1 {
		t.Fatalf("unexpected ledger: %+v err=%v", ledger, err)
	}
}

func TestBotLanguageSelectionAndTemplates(t *testing.T) {
	initTestDB(t)
	svc := &SalesBotService{KeyOverride: "v65-test-key"}

	defCfg, err := svc.GetConfig(1)
	if err != nil || defCfg.BotLanguage != "fa" {
		t.Fatalf("expected default botLanguage 'fa', got %+v err=%v", defCfg, err)
	}
	enMenu := BuildMainMenuKeyboardForLang(true, "en")
	if len(enMenu) == 0 || enMenu[0][0].Text != "Buy Service" {
		t.Fatalf("unexpected English menu: %+v", enMenu)
	}
	faMenu := BuildMainMenuKeyboardForLang(true, "fa")
	if len(faMenu) == 0 || faMenu[0][0].Text != "خرید سرویس" {
		t.Fatalf("unexpected Persian menu: %+v", faMenu)
	}
	enAdmin := BuildAdminOrderKeyboardForLang(42, "en")
	if enAdmin[0][0].Text != "Approve Payment" || enAdmin[0][1].Text != "Reject Payment" {
		t.Fatalf("unexpected English admin keyboard: %+v", enAdmin)
	}
	faAdmin := BuildAdminOrderKeyboardForLang(42, "fa")
	if faAdmin[0][0].Text != "تأیید پرداخت" {
		t.Fatalf("unexpected Persian admin keyboard: %+v", faAdmin)
	}
	enCfg, err := svc.SaveConfig(1, SaveConfigInput{BotLanguage: "en-US"})
	if err != nil || enCfg.BotLanguage != "en" {
		t.Fatalf("expected normalized 'en', got %+v err=%v", enCfg, err)
	}
	if got := RenderTemplate(enCfg, "welcome"); got != DefaultWelcomeTemplateEN {
		t.Fatalf("expected English welcome default, got %q", got)
	}
	if got := RenderTemplate(&model.ResellerBotConfig{BotLanguage: "en", WelcomeMessage: "Custom Hi"}, "welcome"); got != "Custom Hi" {
		t.Fatalf("expected custom override, got %q", got)
	}
	if got := RenderTemplate(&model.ResellerBotConfig{BotLanguage: "fa"}, "rules"); got != DefaultRulesTemplate {
		t.Fatalf("expected Persian rules default, got %q", got)
	}
	ckbMenu := BuildMainMenuKeyboardForLang(true, "ckb")
	if len(ckbMenu) == 0 || ckbMenu[0][0].Text != "کڕینی خزمەتگوزاری" {
		t.Fatalf("unexpected Sorani Kurdish menu: %+v", ckbMenu)
	}
	ckbAdmin := BuildAdminOrderKeyboardForLang(42, "ckb")
	if ckbAdmin[0][0].Text != "پەسەندکردنی پارەدان" || ckbAdmin[0][1].Text != "ڕەتکردنەوەی پارەدان" {
		t.Fatalf("unexpected Sorani Kurdish admin keyboard: %+v", ckbAdmin)
	}
	ckbCfg, err := svc.SaveConfig(1, SaveConfigInput{BotLanguage: "ckb-IQ"})
	if err != nil || ckbCfg.BotLanguage != "ckb" {
		t.Fatalf("expected normalized 'ckb', got %+v err=%v", ckbCfg, err)
	}
	if got := RenderTemplate(ckbCfg, "welcome"); got != DefaultWelcomeTemplateCKB {
		t.Fatalf("expected Sorani Kurdish welcome default, got %q", got)
	}
	if got := RenderTemplate(ckbCfg, "rules"); got != DefaultRulesTemplateCKB {
		t.Fatalf("expected Sorani Kurdish rules default, got %q", got)
	}
	if got := RenderTemplate(ckbCfg, "footer"); got != DefaultFooterTemplateCKB {
		t.Fatalf("expected Sorani Kurdish footer default, got %q", got)
	}
}
