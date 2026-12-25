package salesbot

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestZarinpalProviderCreateAndVerify(t *testing.T) {
	disabled := NewZarinpalProvider(ZarinpalConfig{})
	if _, err := disabled.CreateInvoice(context.Background(), model.SalesOrder{Id: 1, Amount: 50000}); !errors.Is(err, ErrPaymentDisabled) {
		t.Fatalf("expected ErrPaymentDisabled, got %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/pg/v4/payment/request.json":
			_, _ = w.Write([]byte(`{"data":{"code":100,"authority":"A0001","message":"Success"}}`))
		case "/pg/v4/payment/verify.json":
			_, _ = w.Write([]byte(`{"data":{"code":100,"ref_id":987654}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	zp := NewZarinpalProvider(ZarinpalConfig{
		MerchantID:  "test-merchant-id",
		CallbackURL: "https://example.com/callback",
		Sandbox:     true,
		BaseURL:     srv.URL,
	})
	inv, err := zp.CreateInvoice(context.Background(), model.SalesOrder{Id: 42, Amount: 100000})
	if err != nil || inv.InvoiceID != "A0001" {
		t.Fatalf("CreateInvoice: inv=%+v err=%v", inv, err)
	}
	refID, err := zp.VerifyAuthority(context.Background(), "A0001", 100000)
	if err != nil || refID != 987654 {
		t.Fatalf("VerifyAuthority: refID=%d err=%v", refID, err)
	}
}

func TestStarsProviderInvoiceAndVerification(t *testing.T) {
	order := model.SalesOrder{Id: 12, ResellerID: 3, Amount: 250}
	built, err := BuildStarsInvoice(order, "VIP Plan", "30 days access")
	if err != nil || built.Currency != StarsCurrency || built.ProviderToken != "" {
		t.Fatalf("BuildStarsInvoice: %+v err=%v", built, err)
	}
	if err := VerifyStarsPreCheckout(StarsPreCheckoutQuery{
		Currency:       StarsCurrency,
		TotalAmount:    250,
		InvoicePayload: built.Payload,
	}, 250); err != nil {
		t.Fatalf("VerifyStarsPreCheckout: %v", err)
	}
	ev, err := VerifyStarsSuccessfulPayment(StarsSuccessfulPayment{
		Currency:                StarsCurrency,
		TotalAmount:             250,
		InvoicePayload:          built.Payload,
		TelegramPaymentChargeID: "chg_abc",
	}, 250)
	if err != nil || ev.OrderID != 12 || !ev.Paid {
		t.Fatalf("VerifyStarsSuccessfulPayment: ev=%+v err=%v", ev, err)
	}
}

func TestCryptoProviderInvoiceAndHMAC512(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "secret-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"inv-99","invoice_url":"https://nowpayments.io/payment/inv-99"}`))
	}))
	defer srv.Close()

	cp := NewCryptoProvider(CryptoConfig{
		APIKey:  "secret-api-key",
		BaseURL: srv.URL,
	})
	inv, err := cp.CreateInvoice(context.Background(), model.SalesOrder{Id: 9, Amount: 15})
	if err != nil || inv.InvoiceID != "inv-99" {
		t.Fatalf("CreateInvoice crypto: inv=%+v err=%v", inv, err)
	}

	payload := []byte(`{"payment_id":"pay-77","order_id":9,"payment_status":"finished"}`)
	sig512 := ComputeHMACSHA512(payload, "ipn-secret")
	ev, err := cp.VerifyWebhook(payload, sig512, "ipn-secret")
	if err != nil || !ev.Paid || ev.OrderID != 9 {
		t.Fatalf("VerifyWebhook sha512: ev=%+v err=%v", ev, err)
	}
	if _, err := cp.VerifyWebhook(payload, "bad-sig", "ipn-secret"); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature, got %v", err)
	}
}

func TestPaymentProviderRegistry(t *testing.T) {
	reg := NewPaymentProviderRegistry()
	reg.Register(NewZarinpalProvider(ZarinpalConfig{}))
	reg.Register(NewStarsProvider(true))
	reg.Register(NewCryptoProvider(CryptoConfig{}))
	list := reg.List()
	if len(list) != 3 {
		t.Fatalf("expected 3 providers, got %v", list)
	}
	if _, ok := reg.Get("zarinpal"); !ok {
		t.Fatal("expected zarinpal registered")
	}
}
