package service

import (
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func seedStrictTunnelInbound(t *testing.T, listen string) *model.Inbound {
	t.Helper()
	inbound := &model.Inbound{
		UserId:   1,
		Tag:      "strict-tunnel-test",
		Remark:   "Strict Tunnel test",
		Enable:   true,
		Listen:   listen,
		Port:     8443,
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
		t.Fatalf("create strict tunnel inbound: %v", err)
	}
	return inbound
}

func TestInboundLoopbackBoundRequiresExactGeneratedTarget(t *testing.T) {
	for _, tc := range []struct {
		listen string
		want   bool
	}{
		{listen: "127.0.0.1", want: true},
		{listen: "", want: false},
		{listen: "0.0.0.0", want: false},
		{listen: "::1", want: false},
		{listen: "[127.0.0.1]", want: false},
	} {
		if got := inboundLoopbackBound(tc.listen); got != tc.want {
			t.Errorf("inboundLoopbackBound(%q) = %v, want %v", tc.listen, got, tc.want)
		}
	}
}

func TestCloudflareTunnelCreateRollbackRestoresListenerAndDropsPendingRoute(t *testing.T) {
	initPhaseBTestDB(t)
	t.Cleanup(StopPanelManagedCloudflareTunnels)
	inbound := seedStrictTunnelInbound(t, "")
	connector := &model.CloudflareTunnelConnector{
		Name: "strict-create", TunnelID: "12345678-1234-4234-8234-123456789abc", CredentialsEncrypted: "encrypted", Enabled: true,
	}
	if err := database.GetDB().Create(connector).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}

	created, err := (CloudflareTunnelService{}).CreateRoute(CloudflareTunnelRouteInput{
		ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: "edge.example.test",
	})
	if err != nil {
		t.Fatalf("create pending route: %v", err)
	}
	if created.Enabled || !created.LoopbackBound {
		t.Fatalf("created route = %#v, want pending loopback route", created)
	}

	var storedInbound model.Inbound
	var storedRoute model.CloudflareTunnelRoute
	if err := database.GetDB().First(&storedInbound, inbound.Id).Error; err != nil {
		t.Fatalf("load loopback inbound: %v", err)
	}
	if err := database.GetDB().First(&storedRoute, created.ID).Error; err != nil {
		t.Fatalf("load pending route: %v", err)
	}
	if storedInbound.Listen != "127.0.0.1" || storedRoute.Enabled {
		t.Fatalf("pending create did not fail closed: inbound=%#v route=%#v", storedInbound, storedRoute)
	}

	if err := (CloudflareTunnelService{}).RollbackCreateRoute(created.ID); err != nil {
		t.Fatalf("rollback pending route: %v", err)
	}
	if err := database.GetDB().First(&storedInbound, inbound.Id).Error; err != nil {
		t.Fatalf("load restored inbound: %v", err)
	}
	if storedInbound.Listen != "" {
		t.Fatalf("listener after create rollback = %q, want original public bind", storedInbound.Listen)
	}
	if err := database.GetDB().First(&storedRoute, created.ID).Error; err == nil {
		t.Fatal("pending route survived create rollback")
	}
}

func TestCloudflareTunnelDeleteRollbackRestoresStrictBinding(t *testing.T) {
	initPhaseBTestDB(t)
	inbound := seedStrictTunnelInbound(t, "127.0.0.1")
	connector := &model.CloudflareTunnelConnector{
		Name: "strict-delete", TunnelID: "12345678-1234-4234-8234-123456789abc", CredentialsEncrypted: "encrypted", Enabled: true,
	}
	if err := database.GetDB().Create(connector).Error; err != nil {
		t.Fatalf("create connector: %v", err)
	}
	route := &model.CloudflareTunnelRoute{
		ConnectorID: connector.ID, InboundID: inbound.Id, Hostname: "edge.example.test", PreviousListen: "", Enabled: true,
	}
	if err := database.GetDB().Create(route).Error; err != nil {
		t.Fatalf("create route: %v", err)
	}

	restored, err := (CloudflareTunnelService{}).PrepareDeleteRoute(route.ID)
	if err != nil {
		t.Fatalf("prepare delete: %v", err)
	}
	if restored == nil || restored.Listen != "" {
		t.Fatalf("prepared deletion did not restore prior listener: %#v", restored)
	}
	var pendingInbound model.Inbound
	var pendingRoute model.CloudflareTunnelRoute
	if err := database.GetDB().First(&pendingInbound, inbound.Id).Error; err != nil {
		t.Fatalf("load pending inbound: %v", err)
	}
	if err := database.GetDB().First(&pendingRoute, route.ID).Error; err != nil {
		t.Fatalf("load pending route: %v", err)
	}
	if pendingInbound.Listen != "" || pendingRoute.Enabled {
		t.Fatalf("pending deletion should withhold subscriptions: inbound=%#v route=%#v", pendingInbound, pendingRoute)
	}

	if err := (CloudflareTunnelService{}).RollbackDeleteRoute(route.ID); err != nil {
		t.Fatalf("rollback delete: %v", err)
	}
	if err := database.GetDB().First(&pendingInbound, inbound.Id).Error; err != nil {
		t.Fatalf("load rollback inbound: %v", err)
	}
	if err := database.GetDB().First(&pendingRoute, route.ID).Error; err != nil {
		t.Fatalf("load rollback route: %v", err)
	}
	if pendingInbound.Listen != "127.0.0.1" || !pendingRoute.Enabled {
		t.Fatalf("delete rollback did not restore strict binding: inbound=%#v route=%#v", pendingInbound, pendingRoute)
	}
}
