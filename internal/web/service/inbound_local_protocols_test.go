package service

import (
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestGetEnabledLocalInboundsForProtocolsScopesDesiredDaemonState(t *testing.T) {
	setupConflictDB(t)

	remoteNodeID := 42
	rows := []*model.Inbound{
		{Tag: "openvpn-local", Enable: true, Protocol: model.OpenVPN, Settings: `{"clients":[{"email":"openvpn@example.com"}]}`},
		{Tag: "l2tp-local", Enable: true, Protocol: model.L2TP},
		{Tag: "openvpn-disabled", Enable: false, Protocol: model.OpenVPN},
		{Tag: "openvpn-remote", Enable: true, Protocol: model.OpenVPN, NodeID: &remoteNodeID},
		{Tag: "vless-local", Enable: true, Protocol: model.VLESS},
	}
	for _, inbound := range rows {
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatalf("seed inbound %q: %v", inbound.Tag, err)
		}
	}
	if err := database.GetDB().Create(&xray.ClientTraffic{
		InboundId: rows[0].Id,
		Email:     "openvpn@example.com",
		Enable:    true,
	}).Error; err != nil {
		t.Fatalf("seed client traffic: %v", err)
	}

	got, err := (&InboundService{}).GetEnabledLocalInboundsForProtocols(model.L2TP, model.OpenVPN)
	if err != nil {
		t.Fatalf("GetEnabledLocalInboundsForProtocols: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d inbounds, want 2: %#v", len(got), got)
	}
	if got[0].Tag != "openvpn-local" || got[1].Tag != "l2tp-local" {
		t.Fatalf("unexpected selected inbounds: %q, %q", got[0].Tag, got[1].Tag)
	}
	for _, inbound := range got {
		if len(inbound.ClientStats) != 0 {
			t.Fatalf("%q unexpectedly preloaded client stats: %#v", inbound.Tag, inbound.ClientStats)
		}
	}
}

func TestGetEnabledLocalInboundsForProtocolsEmptyProtocolSet(t *testing.T) {
	setupConflictDB(t)

	got, err := (&InboundService{}).GetEnabledLocalInboundsForProtocols()
	if err != nil {
		t.Fatalf("GetEnabledLocalInboundsForProtocols: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want a non-nil empty result", got)
	}
}
