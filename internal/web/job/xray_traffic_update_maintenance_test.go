package job

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestRecoveredUpdateMaintenanceWaitsForOutboundTrafficPersistence(t *testing.T) {
	setupIntegrationDB(t)

	markerPath := filepath.Join(os.Getenv("XUI_DB_FOLDER"), "panel-update-in-progress")
	if err := os.WriteFile(markerPath, []byte("pid=999999999\nstarted=2026-12-17T14:09:00Z\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !service.UpdateMaintenanceRecoveryPending() {
		t.Fatal("clean dead-owner update marker was not eligible for bounded recovery")
	}

	db := database.GetDB()
	if err := db.Exec(`CREATE TRIGGER reject_recovered_update_outbound BEFORE INSERT ON outbound_traffics BEGIN SELECT RAISE(ABORT, 'injected outbound persistence failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	traffic := []*xray.Traffic{{IsOutbound: true, Tag: "recovered-update-test", Up: 17, Down: 23}}
	job := NewXrayTrafficJob()
	job.addOutboundTrafficAndSettleRecoveredUpdateMaintenance(traffic, nil, true)
	if !service.UpdateMaintenanceActive() {
		t.Fatal("outbound persistence failure archived the recovered update marker")
	}
	var count int64
	if err := db.Model(&model.OutboundTraffics{}).Where("tag = ?", traffic[0].Tag).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("failed outbound batch was persisted: %d rows", count)
	}
	if err := db.Exec("DROP TRIGGER reject_recovered_update_outbound").Error; err != nil {
		t.Fatal(err)
	}

	job.addOutboundTrafficAndSettleRecoveredUpdateMaintenance(traffic, nil, true)
	if service.UpdateMaintenanceActive() {
		t.Fatal("successful outbound persistence did not archive the recovered update marker")
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("recovered update marker still exists: %v", err)
	}
	var outbound model.OutboundTraffics
	if err := db.Where("tag = ?", traffic[0].Tag).First(&outbound).Error; err != nil {
		t.Fatal(err)
	}
	if outbound.Up != traffic[0].Up || outbound.Down != traffic[0].Down {
		t.Fatalf("outbound traffic was not durably persisted before recovery: %+v", outbound)
	}
	entries, err := os.ReadDir(filepath.Join(os.Getenv("XUI_DB_FOLDER"), "recovered-update-maintenance"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("recovered update marker was not archived for audit: entries=%d err=%v", len(entries), err)
	}
}
