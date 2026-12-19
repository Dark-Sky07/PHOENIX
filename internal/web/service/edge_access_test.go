package service

import (
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

func TestEdgeAccessEligibility(t *testing.T) {
	base := model.Inbound{Enable: true, Protocol: model.VLESS, Port: 443}
	if ok, reason := edgeAccessEligibility(base, "ws", "tls"); !ok || reason != "" {
		t.Fatalf("WS TLS VLESS should be eligible: ok=%v reason=%q", ok, reason)
	}
	if ok, _ := edgeAccessEligibility(base, "tcp", "tls"); ok {
		t.Fatal("raw TCP must stay direct")
	}
	if ok, _ := edgeAccessEligibility(base, "ws", "reality"); ok {
		t.Fatal("Reality must stay direct")
	}
	remote := base
	remoteNodeID := 12
	remote.NodeID = &remoteNodeID
	if ok, _ := edgeAccessEligibility(remote, "grpc", "tls"); ok {
		t.Fatal("remote-node inbound must not be staged locally")
	}
}

func TestEdgeAccessInboundViewRequiresOriginCertificate(t *testing.T) {
	inbound := model.Inbound{
		Id:             1,
		Enable:         true,
		Protocol:       model.VLESS,
		Port:           443,
		StreamSettings: `{"network":"ws","security":"tls"}`,
	}
	view, err := edgeAccessInboundView(inbound)
	if err != nil {
		t.Fatal(err)
	}
	if view.Eligible || view.OriginCertificateConfigured {
		t.Fatalf("certificate-less inbound must not be stageable: %#v", view)
	}

	inbound.StreamSettings = `{"network":"grpc","security":"tls","tlsSettings":{"certificates":[{}]}}`
	view, err = edgeAccessInboundView(inbound)
	if err != nil || !view.Eligible || !view.OriginCertificateConfigured {
		t.Fatalf("TLS gRPC inbound with certificate should be stageable: view=%#v err=%v", view, err)
	}
}

func seedEligibleEdgeAccessInbound(t *testing.T) *model.Inbound {
	t.Helper()
	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "edge-access-test",
		Remark:   "Edge access test",
		Enable:   true,
		Port:     443,
		Protocol: model.VLESS,
		Settings: `{"clients":[]}`,
		StreamSettings: `{
			"network":"ws",
			"security":"tls",
			"wsSettings":{"path":"/edge"},
			"tlsSettings":{"certificates":[{}]}
		}`,
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create eligible edge inbound: %v", err)
	}
	return inbound
}

func TestEdgeAccessStagePersistsAndStatusReloadsProfile(t *testing.T) {
	setupConflictDB(t)
	inbound := seedEligibleEdgeAccessInbound(t)

	view, err := (&EdgeAccessService{}).Stage(EdgeAccessStageInput{
		InboundID: inbound.Id,
		Hostname:  " Edge.Example.TEST. ",
		Remark:    "Iran edge",
	})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if len(view.Profiles) != 1 || view.Profiles[0].Hostname != "edge.example.test" || !view.DirectFallback {
		t.Fatalf("Stage view does not prove persisted Edge profile: %#v", view)
	}

	var stored model.Inbound
	if err := database.GetDB().First(&stored, inbound.Id).Error; err != nil {
		t.Fatalf("reload staged inbound: %v", err)
	}
	if !strings.Contains(stored.StreamSettings, `"externalProxy"`) || !strings.Contains(stored.StreamSettings, `"subscriptionFallback":true`) {
		t.Fatalf("staged metadata was not written to stream_settings: %s", stored.StreamSettings)
	}

	status, err := (&EdgeAccessService{}).Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.StagedProfiles != 1 {
		t.Fatalf("staged profile count = %d, want 1: %#v", status.StagedProfiles, status)
	}
	if len(status.Inbounds) != 1 || len(status.Inbounds[0].Profiles) != 1 || status.Inbounds[0].Profiles[0].ID != view.Profiles[0].ID {
		t.Fatalf("reloaded status did not contain staged profile: %#v", status)
	}
}

func TestSettingsOnlyPersistenceKeepsStagedEdgeMetadata(t *testing.T) {
	setupConflictDB(t)
	inbound := seedEligibleEdgeAccessInbound(t)

	// This is the stale inbound snapshot a traffic/migration task can hold
	// while the operator stages a profile through a separate request.
	var stale model.Inbound
	if err := database.GetDB().First(&stale, inbound.Id).Error; err != nil {
		t.Fatalf("load stale inbound snapshot: %v", err)
	}
	staged, err := (&EdgeAccessService{}).Stage(EdgeAccessStageInput{InboundID: inbound.Id, Hostname: "edge.example.test"})
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}

	stale.Settings = `{"clients":[],"migrationMarker":true}`
	if err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		return persistInboundSettingsOnly(tx, []*model.Inbound{&stale})
	}); err != nil {
		t.Fatalf("persist settings-only snapshot: %v", err)
	}

	var stored model.Inbound
	if err := database.GetDB().First(&stored, inbound.Id).Error; err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	view, err := edgeAccessInboundView(stored)
	if err != nil {
		t.Fatalf("read stored Edge metadata: %v", err)
	}
	if !edgeAccessViewContainsProfile(view, staged.Profiles[0].ID) || !view.DirectFallback {
		t.Fatalf("settings-only persistence erased staged Edge metadata: %#v", view)
	}
}

func TestEdgeAccessStageRejectsDiscardedDatabaseWrite(t *testing.T) {
	setupConflictDB(t)
	inbound := seedEligibleEdgeAccessInbound(t)
	// SQLite's RAISE(IGNORE) makes UPDATE appear successful at the SQL level
	// unless the service checks RowsAffected. This models a write that did not
	// persist and guards against returning a false UI success response.
	if err := database.GetDB().Exec(`
		CREATE TRIGGER discard_edge_stream_update
		BEFORE UPDATE OF stream_settings ON inbounds
		BEGIN
			SELECT RAISE(IGNORE);
		END;`).Error; err != nil {
		t.Fatalf("install discard trigger: %v", err)
	}

	if _, err := (&EdgeAccessService{}).Stage(EdgeAccessStageInput{InboundID: inbound.Id, Hostname: "edge.example.test"}); err == nil {
		t.Fatal("Stage succeeded although the database discarded stream_settings")
	}
	var stored model.Inbound
	if err := database.GetDB().First(&stored, inbound.Id).Error; err != nil {
		t.Fatalf("reload inbound: %v", err)
	}
	if strings.Contains(stored.StreamSettings, `"externalProxy"`) {
		t.Fatalf("discarded stage unexpectedly left profile metadata: %s", stored.StreamSettings)
	}
}

func TestNormalizeEdgeAccessHostname(t *testing.T) {
	host, err := normalizeEdgeAccessHostname(" Edge.Example.COM. ")
	if err != nil || host != "edge.example.com" {
		t.Fatalf("hostname = %q, err = %v", host, err)
	}
	for _, raw := range []string{"127.0.0.1", "https://edge.example.com", "localhost", "edge example.com"} {
		if _, err := normalizeEdgeAccessHostname(raw); err == nil {
			t.Fatalf("expected %q to be rejected", raw)
		}
	}
}
