package service

import (
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestExportClientsIncludesConsumedTraffic(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "export-traffic-inbound",
		Enable:   true,
		Port:     19601,
		Protocol: model.VLESS,
		Settings: `{"clients":[{"email":"alice@example.com","id":"alice-uuid","enable":true}]}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	client := &model.ClientRecord{
		Email:      "alice@example.com",
		UUID:       "alice-uuid",
		Enable:     true,
		TotalGB:    10737418240,
		ExpiryTime: 1767225600000,
		Reset:      30,
	}
	if err := db.Create(client).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: client.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{
		InboundId:  inbound.Id,
		Enable:     true,
		Email:      client.Email,
		Up:         1234567,
		Down:       9876543,
		LastOnline: 1735680000000,
		Reset:      30,
		ExpiryTime: 1767225600000,
		Total:      10737418240,
	}).Error; err != nil {
		t.Fatalf("create traffic: %v", err)
	}

	env, err := (&ClientService{}).ExportClients(nil, client.Email)
	if err != nil {
		t.Fatalf("ExportClients: %v", err)
	}
	if len(env.Clients) != 1 {
		t.Fatalf("exported clients = %d, want 1", len(env.Clients))
	}
	tr := env.Clients[0].Traffic
	if tr == nil {
		t.Fatal("exported client missing Traffic payload")
	}
	if tr.Up != 1234567 || tr.Down != 9876543 || tr.LastOnline != 1735680000000 || tr.Reset != 30 {
		t.Fatalf("unexpected exported traffic: %+v", tr)
	}
	if tr.ExpiryTime != 1767225600000 || tr.Total != 10737418240 {
		t.Fatalf("unexpected exported traffic limits: %+v", tr)
	}
}

func TestImportClientsRestoresConsumedTrafficForNewAndExistingClients(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "import-traffic-inbound",
		Enable:   true,
		Port:     19602,
		Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	// New client import with consumed traffic.
	report, err := (&ClientService{}).ImportClients(&InboundService{}, ClientTransferEnvelope{
		Format:  clientTransferFormat,
		Version: clientTransferVersion,
		Clients: []ClientTransferEntry{{
			Client: model.Client{
				Email:      "new-traffic@example.com",
				ID:         "11111111-1111-1111-1111-111111111111",
				Enable:     true,
				TotalGB:    5368709120,
				ExpiryTime: 1767225600000,
			},
			InboundIds: []int{inbound.Id},
			Traffic: &ClientTransferTraffic{
				Up:         204800,
				Down:       409600,
				LastOnline: 1735681234000,
				Reset:      7,
				ExpiryTime: 1767225600000,
				Total:      5368709120,
			},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("ImportClients (new): %v", err)
	}
	if report.Failed != 0 || report.Created != 1 {
		t.Fatalf("unexpected new import report: %+v", report)
	}
	var gotNew xray.ClientTraffic
	if err := db.Where("email = ?", "new-traffic@example.com").First(&gotNew).Error; err != nil {
		t.Fatalf("load new client traffic: %v", err)
	}
	if gotNew.Up != 204800 || gotNew.Down != 409600 || gotNew.LastOnline != 1735681234000 || gotNew.Reset != 7 {
		t.Fatalf("new client traffic not restored: %+v", gotNew)
	}

	// Existing client import with updated consumed traffic.
	report, err = (&ClientService{}).ImportClients(&InboundService{}, ClientTransferEnvelope{
		Format:  clientTransferFormat,
		Version: clientTransferVersion,
		Clients: []ClientTransferEntry{{
			Client: model.Client{
				Email:  "new-traffic@example.com",
				Enable: true,
			},
			InboundIds: []int{inbound.Id},
			Traffic: &ClientTransferTraffic{
				Up:         555555,
				Down:       999999,
				LastOnline: 1735689999000,
				Reset:      14,
			},
		}},
	}, nil)
	if err != nil {
		t.Fatalf("ImportClients (existing): %v", err)
	}
	if report.Failed != 0 || report.Updated != 1 {
		t.Fatalf("unexpected existing import report: %+v", report)
	}
	var gotUpdated xray.ClientTraffic
	if err := db.Where("email = ?", "new-traffic@example.com").First(&gotUpdated).Error; err != nil {
		t.Fatalf("load updated client traffic: %v", err)
	}
	if gotUpdated.Up != 555555 || gotUpdated.Down != 999999 || gotUpdated.LastOnline != 1735689999000 || gotUpdated.Reset != 14 {
		t.Fatalf("existing client traffic not restored: %+v", gotUpdated)
	}
	if gotUpdated.Total != 5368709120 || gotUpdated.ExpiryTime != 1767225600000 {
		t.Fatalf("existing client limits unexpectedly overwritten: %+v", gotUpdated)
	}
}

func TestImportClientsWithoutTrafficRemainsBackwardCompatible(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "legacy-transfer-inbound",
		Enable:   true,
		Port:     19603,
		Protocol: model.VLESS,
		Settings: `{"clients":[],"decryption":"none"}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	client := &model.ClientRecord{Email: "legacy@example.com", UUID: "22222222-2222-2222-2222-222222222222", Enable: true}
	if err := db.Create(client).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: client.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatalf("create link: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: client.Email, Up: 777, Down: 888, Enable: true}).Error; err != nil {
		t.Fatalf("create traffic: %v", err)
	}

	report, err := (&ClientService{}).ImportClients(&InboundService{}, ClientTransferEnvelope{
		Format:  clientTransferFormat,
		Version: clientTransferVersion,
		Clients: []ClientTransferEntry{{
			Client:     model.Client{Email: client.Email},
			InboundIds: []int{inbound.Id},
			Traffic:    nil,
		}},
	}, nil)
	if err != nil {
		t.Fatalf("ImportClients (legacy): %v", err)
	}
	if report.Failed != 0 || report.Updated != 1 {
		t.Fatalf("unexpected legacy import report: %+v", report)
	}
	var got xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&got).Error; err != nil {
		t.Fatalf("load legacy traffic: %v", err)
	}
	if got.Up != 777 || got.Down != 888 {
		t.Fatalf("legacy import modified traffic when omitted: %+v", got)
	}
}
