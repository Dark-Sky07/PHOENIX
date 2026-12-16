package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestExportClientsSelectedReturnsOnlyNormalizedExactSubset(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()

	inbound := &model.Inbound{
		Tag:      "selected-export-vless",
		Remark:   "Selected export",
		Enable:   true,
		Port:     23456,
		Protocol: model.VLESS,
		Settings: `{"clients":[]}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	selected := &model.ClientRecord{
		Email:      "Alice@Example.test",
		SubID:      "selected-subscription",
		UUID:       "11111111-1111-1111-1111-111111111111",
		Password:   "selected-password",
		TotalGB:    50,
		Enable:     true,
		Comment:    "portable selected account",
		AllowedIPs: "10.0.0.2/32, fd00::2/128",
	}
	unselected := &model.ClientRecord{Email: "bob@example.test", SubID: "not-exported", Enable: true}
	if err := db.Create(selected).Error; err != nil {
		t.Fatalf("create selected client: %v", err)
	}
	if err := db.Create(unselected).Error; err != nil {
		t.Fatalf("create unselected client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{
		ClientId: selected.Id, InboundId: inbound.Id, FlowOverride: "xtls-rprx-vision",
	}).Error; err != nil {
		t.Fatalf("create selected attachment: %v", err)
	}

	envelope, err := (&ClientService{}).ExportClients(nil, "  alice@example.TEST  ", "ALICE@EXAMPLE.test")
	if err != nil {
		t.Fatalf("ExportClients selected: %v", err)
	}
	if len(envelope.Clients) != 1 {
		t.Fatalf("exported %d clients, want exactly one: %+v", len(envelope.Clients), envelope.Clients)
	}
	entry := envelope.Clients[0]
	if entry.Client.Email != selected.Email || entry.Client.Password != selected.Password || entry.Client.SubID != selected.SubID {
		t.Fatalf("selected configuration was not preserved: %+v", entry.Client)
	}
	if len(entry.Client.AllowedIPs) != 2 || entry.Client.AllowedIPs[0] != "10.0.0.2/32" {
		t.Fatalf("selected protocol configuration was not preserved: %+v", entry.Client.AllowedIPs)
	}
	if len(entry.InboundIds) != 1 || entry.InboundIds[0] != inbound.Id {
		t.Fatalf("selected attachment IDs = %v, want [%d]", entry.InboundIds, inbound.Id)
	}
	if len(entry.InboundRefs) != 1 || entry.InboundRefs[0].Tag != inbound.Tag || entry.InboundRefs[0].FlowOverride == nil || *entry.InboundRefs[0].FlowOverride != "xtls-rprx-vision" {
		t.Fatalf("selected portable attachment was not preserved: %+v", entry.InboundRefs)
	}
	if got := entry.FlowOverrides[strconv.Itoa(inbound.Id)]; got != "xtls-rprx-vision" {
		t.Fatalf("selected flow override = %q, want Vision", got)
	}
}

func TestExportClientsSelectedRejectsUnknownAndOutOfScopeAccounts(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	client := &model.ClientRecord{Email: "owned@example.test", Enable: true}
	if err := db.Create(client).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}

	svc := &ClientService{}
	if _, err := svc.ExportClients(nil, client.Email, "missing@example.test"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing selected client should reject the export, got %v", err)
	}
	if _, err := svc.ExportClients(&ClientTransferScope{
		Reseller: true,
		Emails:   map[string]struct{}{transferEmailKey(client.Email): {}},
	}, "outside@example.test"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("out-of-scope selected client should reject the export, got %v", err)
	}
}
