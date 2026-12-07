package service

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func initResellerTransferDB(t *testing.T, name string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	if err := database.InitDB(filepath.Join(dir, name+".db")); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
}

func seedResellerTransferSource(t *testing.T) (*ResellerTransferEnvelope, model.Client) {
	t.Helper()
	db := database.GetDB()
	reseller := &model.Reseller{
		Username:     "portable-reseller",
		Password:     "source-password-hash",
		Name:         "Portable Reseller",
		Comment:      "migrate me",
		BrandName:    "Portable Network",
		BrandColor:   "#12AB34",
		BrandTheme:   "ocean",
		Enable:       true,
		TrafficLimit: 200,
		ClientLimit:  5,
		ExpiryTime:   1893456000000,
		PricePerGB:   1.5,
		Deposit:      12.75,
	}
	if err := db.Create(reseller).Error; err != nil {
		t.Fatal(err)
	}
	client := model.Client{
		Email:   "portable-client@example.test",
		ID:      "11111111-1111-1111-1111-111111111111",
		SubID:   "portable-subscription-id",
		TotalGB: 100,
		Enable:  true,
		Comment: "client configuration",
		LimitIP: 2,
	}
	inbound := &model.Inbound{
		UserId:   1,
		Port:     24101,
		Tag:      "portable-transfer-inbound",
		Protocol: model.VLESS,
		Enable:   true,
		Settings: clientsSettings(t, []model.Client{client}),
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	record := &model.ClientRecord{Email: client.Email, UUID: client.ID, SubID: client.SubID, TotalGB: client.TotalGB, Enable: client.Enable, Comment: client.Comment, LimitIP: client.LimitIP}
	if err := db.Create(record).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.ClientInbound{ClientId: record.Id, InboundId: inbound.Id},
		&model.ResellerInbound{ResellerId: reseller.Id, InboundId: inbound.Id},
		&model.ResellerClient{ResellerId: reseller.Id, Email: record.Email},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	envelope, err := (&ResellerService{}).ExportTransfer(reseller.Id)
	if err != nil {
		t.Fatalf("ExportTransfer: %v", err)
	}
	return envelope, client
}

func TestResellerTransferRoundTripRestoresAccountOwnershipAndClients(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, sourceClient := seedResellerTransferSource(t)

	serialized, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(serialized, []byte("source-password-hash")) {
		t.Fatal("reseller password hash leaked into portable transfer")
	}
	if envelope.Format != resellerTransferFormat || envelope.Version != resellerTransferVersion {
		t.Fatalf("unexpected transfer envelope: %+v", envelope)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	// Give the target inbound a different primary key. The importer must map
	// by portable tag/protocol/port identity rather than source database ID.
	dummy := &model.Inbound{UserId: 1, Port: 24100, Tag: "unrelated-destination-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	target := &model.Inbound{UserId: 1, Port: 24101, Tag: "portable-transfer-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	if err := db.Create(dummy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(target).Error; err != nil {
		t.Fatal(err)
	}

	report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, *envelope)
	if err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	if !report.CreatedReseller || report.GeneratedPassword == "" || report.ClientReport == nil || report.ClientReport.Created != 1 {
		t.Fatalf("unexpected import report: %+v", report)
	}
	if len(report.GeneratedPassword) != 32 {
		t.Fatalf("generated password length = %d, want 32", len(report.GeneratedPassword))
	}

	var reseller model.Reseller
	if err := db.Where("username = ?", "portable-reseller").First(&reseller).Error; err != nil {
		t.Fatal(err)
	}
	if reseller.Password == "source-password-hash" || reseller.Deposit != 12.75 || reseller.BrandTheme != "ocean" || reseller.BrandColor != "#12AB34" {
		t.Fatalf("account was not safely restored: %+v", reseller)
	}
	var inboundMapping model.ResellerInbound
	if err := db.Where("reseller_id = ? AND inbound_id = ?", reseller.Id, target.Id).First(&inboundMapping).Error; err != nil {
		t.Fatalf("destination inbound was not mapped: %v", err)
	}
	var record model.ClientRecord
	if err := db.Where("email = ?", sourceClient.Email).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	if record.UUID != sourceClient.ID || record.SubID != sourceClient.SubID || record.Comment != sourceClient.Comment {
		t.Fatalf("client configuration did not transfer: %+v", record)
	}
	var clientMapping model.ResellerClient
	if err := db.Where("reseller_id = ? AND email = ?", reseller.Id, sourceClient.Email).First(&clientMapping).Error; err != nil {
		t.Fatalf("client ownership was not restored: %v", err)
	}
	var attachment model.ClientInbound
	if err := db.Where("client_id = ? AND inbound_id = ?", record.Id, target.Id).First(&attachment).Error; err != nil {
		t.Fatalf("client attachment was not remapped to destination inbound: %v", err)
	}

	// An imported account remains a normal destination account: administrators
	// must be able to change its metadata, reset its password, and maintain its
	// inbound ownership without reimporting or weakening the transfer boundary.
	editable := reseller
	editable.Name = "Editable destination reseller"
	editable.Comment = "updated after transfer"
	if err := (&ResellerService{}).Update(&editable, "updated-after-transfer"); err != nil {
		t.Fatalf("update imported reseller: %v", err)
	}
	if _, err := (&ResellerService{}).CheckReseller(editable.Username, "updated-after-transfer"); err != nil {
		t.Fatalf("updated imported reseller cannot authenticate: %v", err)
	}
	if err := (&ResellerService{}).ChangePassword(editable.Id, "reset-after-transfer"); err != nil {
		t.Fatalf("reset imported reseller password: %v", err)
	}
	if _, err := (&ResellerService{}).CheckReseller(editable.Username, "reset-after-transfer"); err != nil {
		t.Fatalf("reset imported reseller password cannot authenticate: %v", err)
	}
	if err := (&ResellerService{}).SetInbounds(editable.Id, []int{target.Id}); err != nil {
		t.Fatalf("set imported reseller inbounds: %v", err)
	}

	var openingTransaction model.ResellerTransaction
	if err := db.Where("reseller_id = ?", reseller.Id).First(&openingTransaction).Error; err != nil || openingTransaction.Balance != 12.75 {
		t.Fatalf("opening transfer balance was not audited: %+v %v", openingTransaction, err)
	}
}

func TestResellerTransferRejectsForeignClientOwnershipBeforeCreatingAccount(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, sourceClient := seedResellerTransferSource(t)
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	target := &model.Inbound{UserId: 1, Port: 24101, Tag: "portable-transfer-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	if err := db.Create(target).Error; err != nil {
		t.Fatal(err)
	}
	other := &model.Reseller{Username: "other-reseller", Password: "hash", Enable: true}
	if err := db.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	existing := &model.ClientRecord{Email: sourceClient.Email, UUID: sourceClient.ID, SubID: sourceClient.SubID, Enable: true}
	if err := db.Create(existing).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.ClientInbound{ClientId: existing.Id, InboundId: target.Id},
		&model.ResellerClient{ResellerId: other.Id, Email: existing.Email},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}

	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, *envelope); err == nil {
		t.Fatalf("foreign ownership was accepted: %+v", report)
	}
	var count int64
	if err := db.Model(&model.Reseller{}).Where("username = ?", envelope.Reseller.Username).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("transfer created a reseller after detecting foreign client ownership")
	}
}
