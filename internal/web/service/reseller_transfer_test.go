package service

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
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
		Email:            "portable-client@example.test",
		ID:               "11111111-1111-1111-1111-111111111111",
		SubID:            "portable-subscription-id",
		TotalGB:          100,
		Enable:           true,
		Comment:          "client configuration",
		LimitIP:          2,
		TgID:             991122,
		SubLastUpdatedAt: 1893456000000,
		SubLastUserAgent: "source-session-metadata",
	}
	inbound := &model.Inbound{
		UserId:   1,
		Port:     24101,
		Tag:      "portable-transfer-inbound",
		Protocol: model.VLESS,
		Enable:   true,
		Total:    987654321,
		Settings: clientsSettings(t, []model.Client{client}),
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatal(err)
	}
	record := &model.ClientRecord{Email: client.Email, UUID: client.ID, SubID: client.SubID, TotalGB: client.TotalGB, Enable: client.Enable, Comment: client.Comment, LimitIP: client.LimitIP, TgID: client.TgID, SubLastUpdatedAt: client.SubLastUpdatedAt, SubLastUserAgent: client.SubLastUserAgent}
	if err := db.Create(record).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.ClientInbound{ClientId: record.Id, InboundId: inbound.Id},
		&model.ResellerInbound{ResellerId: reseller.Id, InboundId: inbound.Id},
		&model.ResellerClient{ResellerId: reseller.Id, Email: record.Email},
		&xray.ClientTraffic{InboundId: inbound.Id, Email: record.Email, Enable: true, Total: record.TotalGB, Up: 10, Down: 20, LastOnline: 1700},
		&model.ClientGlobalTraffic{MasterGuid: "source-master-guid", Email: record.Email, Up: 15, Down: 25, UpdatedAt: 1800},
		&model.ResellerTrafficArchive{ResellerId: reseller.Id, ClientRecordId: record.Id, Email: record.Email, ConsumedBytes: 7, PriorConsumedBytes: 31},
		&model.ResellerTrafficArchive{ResellerId: reseller.Id, ClientRecordId: 99173, Email: "deleted-client@example.test", ConsumedBytes: 11, PriorConsumedBytes: 47},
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
	if bytes.Contains(serialized, []byte("source-password-hash")) || bytes.Contains(serialized, []byte("source-session-metadata")) || bytes.Contains(serialized, []byte(`"deposit"`)) {
		t.Fatal("source secret, ledger state, or session state leaked into portable transfer")
	}
	if envelope.Format != resellerTransferFormat || envelope.Version != resellerTransferVersion || len(envelope.InboundDefinitions) != 1 {
		t.Fatalf("unexpected transfer envelope: %+v", envelope)
	}
	if envelope.Usage == nil || len(envelope.Usage.ClientTraffic) != 1 || len(envelope.Usage.GlobalTraffic) != 1 || len(envelope.Usage.Archives) != 2 {
		t.Fatalf("reseller usage was not included in the V3 envelope: %+v", envelope.Usage)
	}
	if envelope.Clients[0].Client.TgID != 0 || envelope.Clients[0].Client.SubLastUpdatedAt != 0 || envelope.Clients[0].Client.SubLastUserAgent != "" {
		t.Fatalf("source client delivery/session state leaked: %+v", envelope.Clients[0].Client)
	}
	var definitionSettings map[string]any
	if err := json.Unmarshal([]byte(envelope.InboundDefinitions[0].Inbound.Settings), &definitionSettings); err != nil {
		t.Fatal(err)
	}
	if clients, ok := definitionSettings["clients"].([]any); !ok || len(clients) != 0 {
		t.Fatalf("generic inbound definition leaked client credentials: %#v", definitionSettings["clients"])
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	// Give the target inbound a different primary key. The importer must map
	// by portable tag/protocol/port identity rather than source database ID.
	dummy := &model.Inbound{UserId: 1, Port: 24100, Tag: "unrelated-destination-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	target := &model.Inbound{UserId: 1, Port: 24101, Tag: "portable-transfer-inbound", Protocol: model.VLESS, Enable: true, Total: 987654321, Settings: `{"clients":[]}`}
	if err := db.Create(dummy).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(target).Error; err != nil {
		t.Fatal(err)
	}

	report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope)
	if err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	if !report.CreatedReseller || report.GeneratedPassword == "" || report.ClientReport == nil || report.ClientReport.Created != 1 || report.CreatedInboundCount != 0 || report.ReusedInboundCount != 1 || !report.UsageRestored || report.UsageClientCount != 1 || report.UsageArchiveCount != 2 {
		t.Fatalf("unexpected import report: %+v", report)
	}
	if len(report.GeneratedPassword) != 32 {
		t.Fatalf("generated password length = %d, want 32", len(report.GeneratedPassword))
	}

	var reseller model.Reseller
	if err := db.Where("username = ?", "portable-reseller").First(&reseller).Error; err != nil {
		t.Fatal(err)
	}
	if reseller.Password == "source-password-hash" || reseller.Deposit != 0 || reseller.BrandTheme != "ocean" || reseller.BrandColor != "#12AB34" {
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
	if record.UUID != sourceClient.ID || record.SubID != sourceClient.SubID || record.Comment != sourceClient.Comment || record.TgID != 0 || record.SubLastUpdatedAt != 0 || record.SubLastUserAgent != "" {
		t.Fatalf("client configuration did not transfer safely: %+v", record)
	}
	var clientMapping model.ResellerClient
	if err := db.Where("reseller_id = ? AND email = ?", reseller.Id, sourceClient.Email).First(&clientMapping).Error; err != nil {
		t.Fatalf("client ownership was not restored: %v", err)
	}
	var attachment model.ClientInbound
	if err := db.Where("client_id = ? AND inbound_id = ?", record.Id, target.Id).First(&attachment).Error; err != nil {
		t.Fatalf("client attachment was not remapped to destination inbound: %v", err)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", sourceClient.Email).First(&traffic).Error; err != nil {
		t.Fatal(err)
	}
	if traffic.Up != 10 || traffic.Down != 20 || traffic.LastOnline != 1700 {
		t.Fatalf("local client usage was not restored exactly: %+v", traffic)
	}
	var global model.ClientGlobalTraffic
	if err := db.Where("master_guid = ? AND email = ?", "source-master-guid", sourceClient.Email).First(&global).Error; err != nil {
		t.Fatal(err)
	}
	if global.Up != 15 || global.Down != 25 || global.UpdatedAt != 1800 {
		t.Fatalf("global client usage was not restored exactly: %+v", global)
	}
	var archive model.ResellerTrafficArchive
	if err := db.Where("reseller_id = ? AND client_record_id = ?", reseller.Id, record.Id).First(&archive).Error; err != nil {
		t.Fatal(err)
	}
	if archive.ConsumedBytes != 7 || archive.PriorConsumedBytes != 31 || archive.TransferKey == "" {
		t.Fatalf("archived reseller usage was not restored exactly: %+v", archive)
	}
	var tombstone model.ResellerTrafficArchive
	if err := db.Where("reseller_id = ? AND email = ?", reseller.Id, "deleted-client@example.test").First(&tombstone).Error; err != nil {
		t.Fatal(err)
	}
	if tombstone.ClientRecordId >= 0 || tombstone.ConsumedBytes != 11 || tombstone.PriorConsumedBytes != 47 || tombstone.TransferKey == "" {
		t.Fatalf("deleted-client archive was not restored exactly: %+v", tombstone)
	}
	var ledgerCount int64
	if err := db.Model(&model.ResellerTransaction{}).Where("reseller_id = ?", reseller.Id).Count(&ledgerCount).Error; err != nil {
		t.Fatal(err)
	}
	if ledgerCount != 0 {
		t.Fatalf("transfer copied reseller ledger history: %d rows", ledgerCount)
	}
	if replay, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err != nil {
		t.Fatalf("V3 usage transfer was not idempotent: %+v: %v", replay, err)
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
}

func TestResellerTransferCreatesMissingInboundBeforeClients(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, sourceClient := seedResellerTransferSource(t)
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	if err := db.Create(&model.Inbound{UserId: 1, Port: 24100, Tag: "unrelated-destination-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}).Error; err != nil {
		t.Fatal(err)
	}

	report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope)
	if err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	if report.CreatedInboundCount != 1 || report.ReusedInboundCount != 0 || report.InboundCount != 1 || report.ClientReport == nil || report.ClientReport.Created != 1 {
		t.Fatalf("missing inbound was not restored before clients: %+v", report)
	}
	var inbound model.Inbound
	if err := db.Where("tag = ?", "portable-transfer-inbound").First(&inbound).Error; err != nil {
		t.Fatalf("created inbound missing: %v", err)
	}
	if inbound.Id == 0 || inbound.Port != 24101 || inbound.Protocol != model.VLESS || inbound.Total != 987654321 || inbound.UserId != 1 {
		t.Fatalf("created inbound is incomplete or invisible: %+v", inbound)
	}
	visible, err := (&InboundService{}).GetInbounds(1)
	if err != nil {
		t.Fatal(err)
	}
	foundVisible := false
	for _, candidate := range visible {
		if candidate.Id == inbound.Id {
			foundVisible = true
			break
		}
	}
	if !foundVisible {
		t.Fatal("imported inbound is missing from the destination owner's Inbounds page")
	}
	var record model.ClientRecord
	if err := db.Where("email = ?", sourceClient.Email).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	var attachment model.ClientInbound
	if err := db.Where("client_id = ? AND inbound_id = ?", record.Id, inbound.Id).First(&attachment).Error; err != nil {
		t.Fatalf("client was not restored onto created inbound: %v", err)
	}
}

func TestResellerTransferIncludesExplicitClientSharedInboundWithoutGrantingMembership(t *testing.T) {
	initResellerTransferDB(t, "source")
	_, sourceClient := seedResellerTransferSource(t)
	db := database.GetDB()
	shared := &model.Inbound{UserId: 1, Port: 24103, Tag: "portable-client-shared-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	if err := db.Create(shared).Error; err != nil {
		t.Fatal(err)
	}
	var sourceRecord model.ClientRecord
	if err := db.Where("email = ?", sourceClient.Email).First(&sourceRecord).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: sourceRecord.Id, InboundId: shared.Id}).Error; err != nil {
		t.Fatal(err)
	}
	var sourceReseller model.Reseller
	if err := db.Where("username = ?", "portable-reseller").First(&sourceReseller).Error; err != nil {
		t.Fatal(err)
	}
	envelope, err := (&ResellerService{}).ExportTransfer(sourceReseller.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope.Inbounds) != 2 || len(envelope.InboundDefinitions) != 2 {
		t.Fatalf("explicit client attachment inbound was omitted: %+v", envelope)
	}
	assigned := 0
	for _, definition := range envelope.InboundDefinitions {
		if definition.Assigned {
			assigned++
		}
	}
	if assigned != 1 {
		t.Fatalf("shared inbound unexpectedly became reseller membership: %+v", envelope.InboundDefinitions)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db = database.GetDB()
	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	var reseller model.Reseller
	if err := db.Where("username = ?", "portable-reseller").First(&reseller).Error; err != nil {
		t.Fatal(err)
	}
	var direct, importedShared model.Inbound
	if err := db.Where("tag = ?", "portable-transfer-inbound").First(&direct).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("tag = ?", "portable-client-shared-inbound").First(&importedShared).Error; err != nil {
		t.Fatal(err)
	}
	var mappings []model.ResellerInbound
	if err := db.Where("reseller_id = ?", reseller.Id).Find(&mappings).Error; err != nil {
		t.Fatal(err)
	}
	if len(mappings) != 1 || mappings[0].InboundId != direct.Id {
		t.Fatalf("shared inbound membership changed on import: %+v", mappings)
	}
	var record model.ClientRecord
	if err := db.Where("email = ?", sourceClient.Email).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	var attached int64
	if err := db.Model(&model.ClientInbound{}).Where("client_id = ? AND inbound_id IN ?", record.Id, []int{direct.Id, importedShared.Id}).Count(&attached).Error; err != nil {
		t.Fatal(err)
	}
	if attached != 2 {
		t.Fatalf("client attachments were not restored to both relevant inbounds: %d", attached)
	}
}

func TestResellerTransferRestoresFallbackBetweenTransferredInbounds(t *testing.T) {
	initResellerTransferDB(t, "source")
	_, _ = seedResellerTransferSource(t)
	db := database.GetDB()
	var reseller model.Reseller
	if err := db.Where("username = ?", "portable-reseller").First(&reseller).Error; err != nil {
		t.Fatal(err)
	}
	master := &model.Inbound{UserId: 1, Port: 24102, Tag: "portable-transfer-master", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	if err := db.Create(master).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ResellerInbound{ResellerId: reseller.Id, InboundId: master.Id}).Error; err != nil {
		t.Fatal(err)
	}
	var child model.Inbound
	if err := db.Where("tag = ?", "portable-transfer-inbound").First(&child).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.InboundFallback{MasterId: master.Id, ChildId: child.Id, Name: "portable child", Path: "/portable", Xver: 1, SortOrder: 2}).Error; err != nil {
		t.Fatal(err)
	}
	envelope, err := (&ResellerService{}).ExportTransfer(reseller.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(envelope.Fallbacks) != 1 {
		t.Fatalf("fallback was not exported: %+v", envelope.Fallbacks)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db = database.GetDB()
	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	var importedMaster, importedChild model.Inbound
	if err := db.Where("tag = ?", "portable-transfer-master").First(&importedMaster).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("tag = ?", "portable-transfer-inbound").First(&importedChild).Error; err != nil {
		t.Fatal(err)
	}
	var fallback model.InboundFallback
	if err := db.Where("master_id = ? AND child_id = ?", importedMaster.Id, importedChild.Id).First(&fallback).Error; err != nil {
		t.Fatalf("fallback was not restored: %v", err)
	}
	if fallback.Path != "/portable" || fallback.Xver != 1 || fallback.SortOrder != 2 {
		t.Fatalf("fallback configuration changed: %+v", fallback)
	}
}

func TestResellerTransferRejectsSamePortableInboundIdentityWithDifferentConfiguration(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, _ := seedResellerTransferSource(t)
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	conflict := &model.Inbound{UserId: 1, Port: 24102, Tag: "portable-transfer-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}
	if err := db.Create(conflict).Error; err != nil {
		t.Fatal(err)
	}

	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err == nil {
		t.Fatalf("configuration conflict was accepted: %+v", report)
	}
	var resellerCount int64
	if err := db.Model(&model.Reseller{}).Where("username = ?", envelope.Reseller.Username).Count(&resellerCount).Error; err != nil {
		t.Fatal(err)
	}
	if resellerCount != 0 {
		t.Fatal("conflicting transfer created a reseller")
	}
	var inboundCount int64
	if err := db.Model(&model.Inbound{}).Count(&inboundCount).Error; err != nil {
		t.Fatal(err)
	}
	if inboundCount != 1 {
		t.Fatalf("conflicting transfer created extra inbounds: %d", inboundCount)
	}
}

func TestResellerTransferV1StillRequiresMatchingDestinationInbound(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, _ := seedResellerTransferSource(t)
	envelope.Version = 1
	envelope.InboundDefinitions = nil
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")
	db := database.GetDB()
	if err := db.Create(&model.Inbound{UserId: 1, Port: 24101, Tag: "portable-transfer-inbound", Protocol: model.VLESS, Enable: true, Settings: `{"clients":[]}`}).Error; err != nil {
		t.Fatal(err)
	}
	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err != nil {
		t.Fatalf("V1 transfer should remain importable: %+v: %v", report, err)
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

	if report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope); err == nil {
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
