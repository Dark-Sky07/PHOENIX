package service

import (
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

// V2 is the released format that first created missing inbound definitions.
// Its definitions did not carry a destination user ID, which previously left
// a successfully created listener at user_id=0 and therefore invisible in the
// importing administrator's Inbounds page.
func TestResellerTransferV2CreatedInboundIsVisibleToImportingAdministrator(t *testing.T) {
	initResellerTransferDB(t, "source")
	envelope, _ := seedResellerTransferSource(t)
	v3Envelope := *envelope
	envelope.Version = 2
	envelope.Usage = nil // V2 files legitimately have no usage snapshot.
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	initResellerTransferDB(t, "destination")

	report, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope)
	if err != nil {
		t.Fatalf("ImportTransfer: %+v: %v", report, err)
	}
	if report.CreatedInboundCount != 1 || report.RepairedInboundCount != 0 || report.UsageRestored {
		t.Fatalf("unexpected V2 import report: %+v", report)
	}
	var inbound model.Inbound
	if err := database.GetDB().Where("tag = ?", "portable-transfer-inbound").First(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	if inbound.UserId != 1 {
		t.Fatalf("V2 restored inbound owner = %d, want importing user 1", inbound.UserId)
	}
	inbounds, err := (&InboundService{}).GetInbounds(1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, listed := range inbounds {
		if listed.Id == inbound.Id {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("V2 restored inbound is absent from importing administrator's Inbounds page")
	}

	// Simulate a transfer already imported by the released V2 bug, then
	// re-import a fresh V3 export. The exact matching listener is orphaned at
	// user_id=0, so it must be repaired rather than merely reused invisibly.
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("user_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	repair, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, v3Envelope)
	if err != nil {
		t.Fatalf("V3 repair import: %+v: %v", repair, err)
	}
	if repair.RepairedInboundCount != 1 || !repair.UsageRestored {
		t.Fatalf("legacy V2 inbound was not repaired: %+v", repair)
	}
	if err := database.GetDB().Where("id = ?", inbound.Id).First(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	if inbound.UserId != 1 {
		t.Fatalf("repaired V2 inbound owner = %d, want importing user 1", inbound.UserId)
	}

	// A matching listener that another destination administrator owns must
	// remain theirs. The V2 repair path is strictly for the legacy zero-owner
	// orphan and must never turn re-import into listener takeover.
	if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("user_id", 2).Error; err != nil {
		t.Fatal(err)
	}
	nonzeroOwner, err := (&ResellerService{}).ImportTransfer(&InboundService{}, 1, *envelope)
	if err != nil {
		t.Fatalf("nonzero-owner V2 re-import: %+v: %v", nonzeroOwner, err)
	}
	if nonzeroOwner.RepairedInboundCount != 0 {
		t.Fatalf("nonzero destination owner was unexpectedly repaired: %+v", nonzeroOwner)
	}
	if err := database.GetDB().Where("id = ?", inbound.Id).First(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	if inbound.UserId != 2 {
		t.Fatalf("nonzero destination owner was overwritten with %d, want 2", inbound.UserId)
	}
}
