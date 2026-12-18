package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestBuildDirectAccessStatusDiscoversOnlyWireGuardLocations(t *testing.T) {
	template := directAccessTemplate{
		Outbounds: []map[string]any{
			{
				"tag":      "windscribe-de",
				"protocol": "wireguard",
				"settings": map[string]any{"secretKey": "must-not-be-returned"},
			},
			{"tag": "windscribe-us", "protocol": "wireguard"},
			{"tag": "direct", "protocol": "freedom"},
		},
	}
	template.Routing.Rules = []map[string]any{
		{
			"type":        "field",
			"inboundTag":  []any{"in-de"},
			"domain":      []any{"geosite:private-only"},
			"outboundTag": "direct",
		},
		{
			"type":        "field",
			"inboundTag":  []any{"in-de"},
			"outboundTag": "windscribe-de",
		},
		{
			"type":        "field",
			"inboundTag":  []any{"in-us"},
			"outboundTag": "windscribe-us",
		},
		{
			"type":        "field",
			"inboundTag":  []any{"in-direct"},
			"outboundTag": "direct",
		},
	}
	inbounds := []directAccessInbound{
		{Id: 1, Remark: "Germany", Enable: true, Protocol: model.VLESS, Tag: "in-de"},
		{Id: 2, Remark: "", Enable: true, Protocol: model.Trojan, Tag: "in-us"},
		{Id: 3, Remark: "Direct", Enable: true, Protocol: model.VLESS, Tag: "in-direct"},
		{Id: 4, Remark: "No route", Enable: false, Protocol: model.VLESS, Tag: "in-none"},
	}

	status, err := buildDirectAccessStatus(template, inbounds, map[string]DirectAccessHealth{
		"windscribe-de": {CheckedAt: 100, Success: true, Delay: 42, EgressIP: "198.51.100.9", CountryCode: "DE"},
		"windscribe-us": {CheckedAt: 100, Success: false, Error: "timeout"},
	}, time.UnixMilli(99))
	if err != nil {
		t.Fatalf("buildDirectAccessStatus: %v", err)
	}

	if status.Summary.LocalInbounds != 4 || status.Summary.RoutedInbounds != 3 {
		t.Fatalf("unexpected inbound summary: %+v", status.Summary)
	}
	if status.Summary.WireGuardLocations != 2 || status.Summary.HealthyLocations != 1 || status.Summary.UnhealthyLocations != 1 {
		t.Fatalf("unexpected health summary: %+v", status.Summary)
	}
	if status.Summary.LastAutomaticCheck != 99 {
		t.Fatalf("LastAutomaticCheck = %d, want 99", status.Summary.LastAutomaticCheck)
	}
	if status.Summary.AutomaticIntervalSec != int64(directAccessProbeInterval/time.Second) {
		t.Fatalf("AutomaticIntervalSec = %d", status.Summary.AutomaticIntervalSec)
	}
	if len(status.Locations) != 2 {
		t.Fatalf("locations = %+v, want exactly the two WireGuard routes", status.Locations)
	}

	de := status.Locations[0]
	if de.Label != "Germany" || de.Route.OutboundTag != "windscribe-de" || !de.Route.UsesWireGuard {
		t.Fatalf("unexpected DE location: %+v", de)
	}
	if de.Route.Kind != "fixed" || de.Route.RuleIndex != 1 || de.Route.ConditionalRuleCount != 1 {
		t.Fatalf("conditional rule handling drifted: %+v", de.Route)
	}
	if de.Route.HasSameLocationFailover {
		t.Fatal("a single WireGuard tag must not be presented as an automatic same-location failover")
	}
	if de.Health == nil || !de.Health.Success || de.Health.CountryCode != "DE" {
		t.Fatalf("DE health = %+v", de.Health)
	}

	us := status.Locations[1]
	if us.Label != "in-us" || us.Health == nil || us.Health.Success || us.Health.Error != "timeout" {
		t.Fatalf("unexpected US location: %+v", us)
	}

	// The panel response must never contain raw outbound settings such as a
	// WireGuard private key, even though they are present in the template.
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) == "" || containsJSON(encoded, "must-not-be-returned") {
		t.Fatalf("sensitive outbound settings leaked in status: %s", encoded)
	}
}

func TestResolveDirectAccessRouteDoesNotPretendConditionalRuleIsDefault(t *testing.T) {
	outbounds := map[string]map[string]any{
		"windscribe-fr": {"tag": "windscribe-fr", "protocol": "wireguard"},
	}
	rules := []map[string]any{
		{
			"type":        "field",
			"inboundTag":  []string{"in-fr"},
			"domain":      []string{"geosite:fr"},
			"outboundTag": "windscribe-fr",
		},
	}

	route := resolveDirectAccessRoute(rules, "in-fr", outbounds)
	if route.Kind != "conditional" || !route.UsesWireGuard || route.ConditionalRuleCount != 1 {
		t.Fatalf("conditional-only route = %+v", route)
	}
	if route.HasSameLocationFailover {
		t.Fatal("conditional route must not invent a backup")
	}
}

func TestDirectAccessRuleHelpers(t *testing.T) {
	if !directAccessRuleContainsInbound(map[string]any{"inboundTag": []any{"a", "b"}}, "b") {
		t.Fatal("[]any inbound tag was not recognised")
	}
	if !directAccessRuleContainsInbound(map[string]any{"inboundTag": []string{"a", "b"}}, "a") {
		t.Fatal("[]string inbound tag was not recognised")
	}
	if directAccessRuleIsConditional(map[string]any{"type": "field", "inboundTag": []any{"a"}, "outboundTag": "wg"}) {
		t.Fatal("plain inbound -> outbound rule should not be conditional")
	}
	if !directAccessRuleIsConditional(map[string]any{"type": "field", "inboundTag": []any{"a"}, "network": "udp", "outboundTag": "wg"}) {
		t.Fatal("rule with network matcher should be conditional")
	}
}

func containsJSON(raw []byte, value string) bool {
	for i := 0; i+len(value) <= len(raw); i++ {
		if string(raw[i:i+len(value)]) == value {
			return true
		}
	}
	return false
}
