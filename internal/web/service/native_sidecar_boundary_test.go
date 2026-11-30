package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/singbox"
	"github.com/Dark-Sky07/phoenix/internal/web/runtime"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"gorm.io/gorm"
)

func nativeAnyTLSSettings(t *testing.T, clients []model.Client) string {
	t.Helper()
	return `{"certificate":{"source":"panel"},"clients":` + stringMustJSON(t, clients) + `}`
}

func stringMustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestNativeClientMutationsDoNotRequireXrayAndPreserveCanonicalData(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	oldRuntime := runtime.GetManager()
	runtime.SetManager(nil)
	t.Cleanup(func() { runtime.SetManager(oldRuntime) })

	inbound := mkInbound(t, 39443, model.AnyTLS, nativeAnyTLSSettings(t, nil))
	clientSvc, inboundSvc := &ClientService{}, &InboundService{}

	first := model.Client{
		Email: "first@native.test", Password: "first-secret", Enable: true,
		SubID: "native-subscription", TotalGB: 123456, ExpiryTime: 987654,
		Group: "native-users", Comment: "canonical metadata",
	}
	if restart, err := clientSvc.AddInboundClient(inboundSvc, &model.Inbound{
		Id: inbound.Id, Settings: clientsSettings(t, []model.Client{first}),
	}); err != nil || restart {
		t.Fatalf("native add: restart=%v err=%v", restart, err)
	}

	var canonical model.ClientRecord
	if err := db.Where("email = ?", first.Email).First(&canonical).Error; err != nil {
		t.Fatalf("load canonical native client: %v", err)
	}
	if canonical.SubID != first.SubID || canonical.TotalGB != first.TotalGB || canonical.ExpiryTime != first.ExpiryTime || canonical.Group != first.Group {
		t.Fatalf("native add lost canonical metadata: %+v", canonical)
	}

	first.Password = "first-rotated"
	if restart, err := clientSvc.UpdateInboundClient(inboundSvc, &model.Inbound{
		Id: inbound.Id, Settings: clientsSettings(t, []model.Client{first}),
	}, first.Email); err != nil || restart {
		t.Fatalf("native update: restart=%v err=%v", restart, err)
	}

	second := model.Client{Email: "second@native.test", Password: "second-secret", Enable: true, SubID: "second-sub"}
	if restart, err := clientSvc.AddInboundClient(inboundSvc, &model.Inbound{
		Id: inbound.Id, Settings: clientsSettings(t, []model.Client{second}),
	}); err != nil || restart {
		t.Fatalf("second native add: restart=%v err=%v", restart, err)
	}
	if restart, err := clientSvc.DelInboundClientByEmail(inboundSvc, inbound.Id, first.Email, true); err != nil || restart {
		t.Fatalf("native delete: restart=%v err=%v", restart, err)
	}

	var saved model.Inbound
	if err := db.First(&saved, inbound.Id).Error; err != nil {
		t.Fatal(err)
	}
	settings, err := singbox.ParseSettings(model.AnyTLS, saved.Settings)
	if err != nil {
		t.Fatalf("native settings lost closed-schema validity: %v\n%s", err, saved.Settings)
	}
	if len(settings.Clients) != 1 || settings.Clients[0].Email != second.Email || settings.Clients[0].Password != second.Password {
		t.Fatalf("unexpected native credentials after mutations: %#v", settings.Clients)
	}
	for _, forbidden := range []string{"subId", "totalGB", "expiryTime", "group", "comment", "created_at", "updated_at"} {
		if strings.Contains(saved.Settings, forbidden) {
			t.Fatalf("native sidecar settings leaked canonical field %q: %s", forbidden, saved.Settings)
		}
	}

	if restart, err := clientSvc.DelInboundClientByEmail(inboundSvc, inbound.Id, second.Email, true); err == nil || restart {
		t.Fatalf("removing final native credential: restart=%v err=%v, want validation error without Xray recovery", restart, err)
	}
	var afterRejected model.Inbound
	if err := db.First(&afterRejected, inbound.Id).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := singbox.ParseSettings(model.AnyTLS, afterRejected.Settings); err != nil {
		t.Fatalf("final-client rejection persisted invalid native settings: %v", err)
	}
}

func TestNativeInboundCreateSeedsCanonicalRecordBeforeSettingsNormalization(t *testing.T) {
	setupBulkDB(t)
	oldRuntime := runtime.GetManager()
	runtime.SetManager(nil)
	t.Cleanup(func() { runtime.SetManager(oldRuntime) })

	client := model.Client{
		Email: "inbound-create@native.test", Password: "create-secret", Enable: true,
		SubID: "inbound-create-sub", TotalGB: 77, ExpiryTime: 88, Comment: "kept outside sidecar",
	}
	inbound, restart, err := (&InboundService{}).AddInbound(&model.Inbound{
		Tag:      "native-inbound-create",
		Enable:   true,
		Listen:   "0.0.0.0",
		Port:     39446,
		Protocol: model.AnyTLS,
		Settings: nativeAnyTLSSettings(t, []model.Client{client}),
	})
	if err != nil || restart {
		t.Fatalf("AddInbound native: restart=%v err=%v", restart, err)
	}

	var canonical model.ClientRecord
	if err := database.GetDB().Where("email = ?", client.Email).First(&canonical).Error; err != nil {
		t.Fatalf("load canonical client: %v", err)
	}
	if canonical.SubID != client.SubID || canonical.TotalGB != client.TotalGB || canonical.ExpiryTime != client.ExpiryTime || canonical.Comment != client.Comment {
		t.Fatalf("AddInbound lost canonical payload: %+v", canonical)
	}
	if _, err := singbox.ParseSettings(model.AnyTLS, inbound.Settings); err != nil {
		t.Fatalf("stored native inbound is not closed-schema valid: %v", err)
	}
	if strings.Contains(inbound.Settings, "inbound-create-sub") || strings.Contains(inbound.Settings, "kept outside sidecar") {
		t.Fatalf("AddInbound persisted canonical values in sidecar settings: %s", inbound.Settings)
	}
}

func TestNativeQuotaDisableKeepsClosedSettingsAndUsesTrafficGate(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	previousProcess := p
	p = nil
	t.Cleanup(func() { p = previousProcess })

	client := model.Client{Email: "quota@native.test", Password: "quota-secret", Enable: true, SubID: "quota-sub", TotalGB: 100}
	inbound := mkInbound(t, 39444, model.AnyTLS, nativeAnyTLSSettings(t, []model.Client{client}))
	if err := (&ClientService{}).SyncInbound(nil, inbound.Id, []model.Client{client}); err != nil {
		t.Fatalf("seed native link: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: client.Email, Total: 100, Up: 100, Enable: true}).Error; err != nil {
		t.Fatal(err)
	}

	var count int64
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, got, _, err := (&InboundService{}).disableInvalidClients(tx)
		count = got
		return err
	}); err != nil {
		t.Fatalf("disable native quota: %v", err)
	}
	if count != 1 {
		t.Fatalf("disabled count = %d, want 1", count)
	}

	var saved model.Inbound
	if err := db.First(&saved, inbound.Id).Error; err != nil {
		t.Fatal(err)
	}
	settings, err := singbox.ParseSettings(model.AnyTLS, saved.Settings)
	if err != nil {
		t.Fatalf("quota disable corrupted native schema: %v\n%s", err, saved.Settings)
	}
	if len(settings.Clients) != 1 || !settings.Clients[0].Enable {
		t.Fatalf("quota gate must retain credential envelope for desired-state filtering: %#v", settings.Clients)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&traffic).Error; err != nil || traffic.Enable {
		t.Fatalf("traffic gate was not disabled: %+v %v", traffic, err)
	}
	var canonical model.ClientRecord
	if err := db.Where("email = ?", client.Email).First(&canonical).Error; err != nil || canonical.Enable {
		t.Fatalf("canonical client was not disabled: %+v %v", canonical, err)
	}
}

func TestNativeDepletedCleanupRetainsFinalCredentialAndAvoidsXrayPlan(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	client := model.Client{Email: "cleanup@native.test", Password: "cleanup-secret", Enable: true, SubID: "cleanup-sub", TotalGB: 10}
	inbound := mkInbound(t, 39445, model.AnyTLS, nativeAnyTLSSettings(t, []model.Client{client}))
	if err := (&ClientService{}).SyncInbound(nil, inbound.Id, []model.Client{client}); err != nil {
		t.Fatalf("seed native link: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{Email: client.Email, Total: 10, Up: 10, Enable: false, Reset: 0}).Error; err != nil {
		t.Fatal(err)
	}

	if err := (&InboundService{}).DelDepletedClients(-1); err != nil {
		t.Fatalf("depleted native cleanup: %v", err)
	}
	var saved model.Inbound
	if err := db.First(&saved, inbound.Id).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := singbox.ParseSettings(model.AnyTLS, saved.Settings); err != nil {
		t.Fatalf("depleted cleanup invalidated native sidecar settings: %v", err)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&traffic).Error; err != nil {
		t.Fatalf("depleted cleanup discarded native traffic gate: %v", err)
	}

	batch := newTrafficMutationBatch()
	batch.localPlans = append(batch.localPlans, trafficLocalApplyPlan{
		action:  trafficRemoveUser,
		inbound: model.Inbound{Id: inbound.Id, Tag: inbound.Tag, Protocol: model.AnyTLS},
		email:   client.Email,
	})
	if (&InboundService{}).applyTrafficMutationBatch(batch) {
		t.Fatal("native traffic plan attempted Xray recovery instead of sidecar reconciliation")
	}
}
