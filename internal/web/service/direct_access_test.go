package service

import (
	"encoding/json"
	"fmt"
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

func TestBuildDirectAccessStatusKeepsActivatedSameLocationVisible(t *testing.T) {
	template := directAccessTemplate{Outbounds: []map[string]any{
		{"tag": "windscribe-de-primary", "protocol": "wireguard"},
		{"tag": "windscribe-de-backup", "protocol": "wireguard"},
	}}
	template.Routing.Rules = []map[string]any{{
		"type": "field", "inboundTag": []any{"in-de"}, "balancerTag": "phoenix-direct-test-de",
	}}
	groups := []model.DirectAccessFailoverGroup{{
		ID: 1, Location: "Germany", InboundTag: "in-de", PrimaryOutboundTag: "windscribe-de-primary",
		BackupOutboundTags: `["windscribe-de-backup"]`, BalancerTag: "phoenix-direct-test-de", Enabled: true,
		ActiveOutboundTag: "windscribe-de-backup", VerifiedCountryCode: "DE",
	}}
	status, err := buildDirectAccessStatusWithGroups(template, []directAccessInbound{{Id: 7, Remark: "Germany", Enable: true, Protocol: model.VLESS, Tag: "in-de"}}, map[string]DirectAccessHealth{
		"windscribe-de-backup": {Success: true, CountryCode: "DE", EgressIP: "198.51.100.11"},
	}, time.Time{}, groups)
	if err != nil {
		t.Fatalf("buildDirectAccessStatusWithGroups: %v", err)
	}
	if status.Summary.ActiveFailoverGroups != 1 || len(status.Locations) != 1 || len(status.FailoverGroups) != 1 {
		t.Fatalf("unexpected active group status: %+v", status)
	}
	location := status.Locations[0]
	if location.Route.Kind != "managed-failover" || !location.Route.HasSameLocationFailover || location.Route.OutboundTag != "windscribe-de-backup" {
		t.Fatalf("managed location = %+v", location)
	}
	if len(status.WireGuardEgresses) != 2 {
		t.Fatalf("safe egress list = %+v", status.WireGuardEgresses)
	}
}

func TestDirectAccessFailoverTemplateIsScopedAndReversible(t *testing.T) {
	group := model.DirectAccessFailoverGroup{
		InboundTag:         "in-de",
		PrimaryOutboundTag: "windscribe-de-primary",
		BackupOutboundTags: `["windscribe-de-backup"]`,
		BalancerTag:        "phoenix-direct-test-de",
	}
	raw := `{
		"outbounds": [
			{"tag":"windscribe-de-primary","protocol":"wireguard"},
			{"tag":"windscribe-de-backup","protocol":"wireguard"},
			{"tag":"windscribe-us","protocol":"wireguard"}
		],
		"routing": {
			"balancers":[{"tag":"operator-balancer","selector":["windscribe-us"]}],
			"rules":[
				{"type":"field","inboundTag":["in-de"],"domain":["geosite:private"],"outboundTag":"direct"},
				{"type":"field","inboundTag":["in-de"],"outboundTag":"windscribe-de-primary"},
				{"type":"field","inboundTag":["in-us"],"outboundTag":"windscribe-us"}
			]
		}
	}`

	enabled, err := enableDirectAccessFailoverInTemplate(raw, group)
	if err != nil {
		t.Fatalf("enableDirectAccessFailoverInTemplate: %v", err)
	}
	var enabledConfig map[string]any
	if err := json.Unmarshal([]byte(enabled), &enabledConfig); err != nil {
		t.Fatal(err)
	}
	routing := enabledConfig["routing"].(map[string]any)
	rules := routing["rules"].([]any)
	conditional := rules[0].(map[string]any)
	if conditional["outboundTag"] != "direct" || conditional["balancerTag"] != nil {
		t.Fatalf("conditional route was changed: %+v", conditional)
	}
	managed := rules[1].(map[string]any)
	if managed["outboundTag"] != nil || managed["balancerTag"] != group.BalancerTag {
		t.Fatalf("primary route was not converted exactly once: %+v", managed)
	}
	other := rules[2].(map[string]any)
	if other["outboundTag"] != "windscribe-us" || other["balancerTag"] != nil {
		t.Fatalf("unrelated route was changed: %+v", other)
	}
	balancers := routing["balancers"].([]any)
	if len(balancers) != 2 {
		t.Fatalf("balancers = %+v, want existing plus managed", balancers)
	}

	disabled, err := disableDirectAccessFailoverInTemplate(enabled, group)
	if err != nil {
		t.Fatalf("disableDirectAccessFailoverInTemplate: %v", err)
	}
	var restored map[string]any
	if err := json.Unmarshal([]byte(disabled), &restored); err != nil {
		t.Fatal(err)
	}
	restoredRouting := restored["routing"].(map[string]any)
	restoredRules := restoredRouting["rules"].([]any)
	primary := restoredRules[1].(map[string]any)
	if primary["outboundTag"] != group.PrimaryOutboundTag || primary["balancerTag"] != nil {
		t.Fatalf("primary route did not restore: %+v", primary)
	}
	restoredBalancers := restoredRouting["balancers"].([]any)
	if len(restoredBalancers) != 1 || restoredBalancers[0].(map[string]any)["tag"] != "operator-balancer" {
		t.Fatalf("operator balancer was not preserved: %+v", restoredBalancers)
	}
}

func TestDirectAccessFailoverRequiresCurrentSameCountryHealthEvidence(t *testing.T) {
	candidates := []string{"de-primary", "de-backup"}
	health := map[string]DirectAccessHealth{
		"de-primary": {Success: true, EgressIP: "198.51.100.10", CountryCode: "DE"},
		"de-backup":  {Success: true, EgressIP: "198.51.100.11", CountryCode: "DE"},
	}
	country, err := provenDirectAccessGroupCountry(candidates, health, "")
	if err != nil || country != "DE" {
		t.Fatalf("country proof = %q, %v", country, err)
	}
	health["de-backup"] = DirectAccessHealth{Success: true, EgressIP: "198.51.100.11", CountryCode: "US"}
	if _, err := provenDirectAccessGroupCountry(candidates, health, ""); err == nil {
		t.Fatal("a different-country backup must not be accepted")
	}
}

func TestSelectHealthySameLocationBackupNeverCrossesCountry(t *testing.T) {
	candidates := []string{"de-primary", "de-slow", "us-fast"}
	health := map[string]DirectAccessHealth{
		"de-slow": {Success: true, Delay: 90, CountryCode: "DE", EgressIP: "198.51.100.20"},
		"us-fast": {Success: true, Delay: 5, CountryCode: "US", EgressIP: "198.51.100.21"},
	}
	if got := selectHealthySameLocationBackup(candidates, "de-primary", health, "DE"); got != "de-slow" {
		t.Fatalf("backup = %q, want only same-country candidate", got)
	}
	if got := selectHealthySameLocationBackup(candidates, "de-primary", health, "FR"); got != "" {
		t.Fatalf("backup = %q, want no unproven cross-location choice", got)
	}
}

func TestDirectAccessFailoverDryRunOnlyOffersCurrentSameCountryBackup(t *testing.T) {
	group := model.DirectAccessFailoverGroup{
		ID:                  17,
		Location:            "Germany",
		PrimaryOutboundTag:  "de-primary",
		BackupOutboundTags:  `["de-backup","us-fast"]`,
		ActiveOutboundTag:   "de-primary",
		VerifiedCountryCode: "DE",
	}
	result, err := buildDirectAccessFailoverDryRun(group, map[string]DirectAccessHealth{
		"de-primary": {Success: false, Error: "simulated outage"},
		"de-backup":  {Success: true, Delay: 72, CountryCode: "DE", EgressIP: "198.51.100.31"},
		"us-fast":    {Success: true, Delay: 4, CountryCode: "US", EgressIP: "198.51.100.32"},
	}, 123)
	if err != nil {
		t.Fatalf("buildDirectAccessFailoverDryRun: %v", err)
	}
	if !result.WouldFailOver || result.EligibleBackupOutbound != "de-backup" || result.SimulatedFailedOutbound != "de-primary" {
		t.Fatalf("dry run = %+v", result)
	}
	if len(result.Candidates) != 3 || !result.Candidates[1].Eligible || result.Candidates[2].Eligible {
		t.Fatalf("candidate evidence = %+v", result.Candidates)
	}
}

func TestDirectAccessFailoverCooldownIsBoundedAndVisible(t *testing.T) {
	group := model.DirectAccessFailoverGroup{CooldownUntil: 200}
	if !directAccessFailoverCooldownActive(group, 199) {
		t.Fatal("expected cooldown before its recorded deadline")
	}
	if directAccessFailoverCooldownActive(group, 200) {
		t.Fatal("cooldown must end exactly at its recorded deadline")
	}
}

func TestDirectAccessAutomaticCandidatesNeverReturnBackupToPrimary(t *testing.T) {
	candidates := []string{"primary", "backup-a", "backup-b"}
	whenPrimaryActive := directAccessAutomaticFailoverCandidates(candidates, "primary", "primary")
	if len(whenPrimaryActive) != 3 || whenPrimaryActive[0] != "primary" {
		t.Fatalf("primary-active candidates = %#v", whenPrimaryActive)
	}
	whenBackupActive := directAccessAutomaticFailoverCandidates(candidates, "primary", "backup-a")
	if len(whenBackupActive) != 2 || whenBackupActive[0] != "backup-a" || whenBackupActive[1] != "backup-b" {
		t.Fatalf("backup-active candidates = %#v, want primary excluded", whenBackupActive)
	}
}

func TestDirectAccessSuggestionsUseFreshCountryEvidenceWithoutTagInference(t *testing.T) {
	now := time.Now().UnixMilli()
	status := &DirectAccessStatus{
		Locations: []DirectAccessLocation{
			{
				InboundTag: "in-operator-label",
				Label:      "Operator's Germany label",
				Enabled:    true,
				Route:      DirectAccessRoute{Kind: "fixed", OutboundTag: "primary-not-a-country-name", UsesWireGuard: true},
				Health:     &DirectAccessHealth{CheckedAt: now, Success: true, Delay: 30, EgressIP: "198.51.100.1", CountryCode: "DE"},
			},
			{
				InboundTag: "in-existing-group",
				Label:      "Already staged",
				Enabled:    true,
				Route:      DirectAccessRoute{Kind: "fixed", OutboundTag: "primary-not-a-country-name", UsesWireGuard: true},
				Health:     &DirectAccessHealth{CheckedAt: now, Success: true, EgressIP: "198.51.100.1", CountryCode: "DE"},
			},
		},
		WireGuardEgresses: []DirectAccessEgress{
			{Tag: "primary-not-a-country-name", Health: &DirectAccessHealth{CheckedAt: now, Success: true, Delay: 30, EgressIP: "198.51.100.1", CountryCode: "DE"}},
			{Tag: "another-tag", Health: &DirectAccessHealth{CheckedAt: now, Success: true, Delay: 80, EgressIP: "198.51.100.2", CountryCode: "DE"}},
			{Tag: "fast-but-name-means-nothing", Health: &DirectAccessHealth{CheckedAt: now, Success: true, Delay: 10, EgressIP: "198.51.100.3", CountryCode: "DE"}},
			{Tag: "wrong-country", Health: &DirectAccessHealth{CheckedAt: now, Success: true, Delay: 1, EgressIP: "198.51.100.4", CountryCode: "US"}},
		},
		FailoverGroups: []DirectAccessFailoverGroupView{{InboundTag: "in-existing-group"}},
	}

	suggestions := buildDirectAccessFailoverSuggestions(status, now)
	if len(suggestions) != 1 {
		t.Fatalf("suggestions = %#v, want only the ungrouped fixed route", suggestions)
	}
	suggestion := suggestions[0]
	if suggestion.Location != "Operator's Germany label" || suggestion.CountryCode != "DE" || suggestion.State != "ready" {
		t.Fatalf("suggestion = %#v", suggestion)
	}
	if suggestion.EligibleBackupCount != 2 || len(suggestion.Candidates) != 2 || suggestion.Candidates[0].OutboundTag != "fast-but-name-means-nothing" || suggestion.Candidates[1].OutboundTag != "another-tag" {
		t.Fatalf("candidates = %#v, want same-country candidates ordered by delay", suggestion.Candidates)
	}
}

func TestDirectAccessSuggestionsCapOnlyTheStagedBackupList(t *testing.T) {
	now := time.Now().UnixMilli()
	egresses := []DirectAccessEgress{{Tag: "primary", Health: &DirectAccessHealth{CheckedAt: now, Success: true, EgressIP: "198.51.100.1", CountryCode: "DE"}}}
	for i := 0; i < directAccessFailoverMaxBackups+1; i++ {
		egresses = append(egresses, DirectAccessEgress{Tag: fmt.Sprintf("backup-%d", i), Health: &DirectAccessHealth{CheckedAt: now, Success: true, Delay: int64(i + 1), EgressIP: fmt.Sprintf("198.51.100.%d", i+2), CountryCode: "DE"}})
	}
	suggestions := buildDirectAccessFailoverSuggestions(&DirectAccessStatus{
		Locations: []DirectAccessLocation{{
			InboundTag: "in-de",
			Label:      "Operator location",
			Enabled:    true,
			Route:      DirectAccessRoute{Kind: "fixed", OutboundTag: "primary", UsesWireGuard: true},
			Health:     egresses[0].Health,
		}},
		WireGuardEgresses: egresses,
	}, now)
	if len(suggestions) != 1 || suggestions[0].EligibleBackupCount != directAccessFailoverMaxBackups+1 || len(suggestions[0].Candidates) != directAccessFailoverMaxBackups {
		t.Fatalf("capped suggestions = %#v", suggestions)
	}
}

func TestDirectAccessManualEvidenceRefreshIncludesUnusedWireGuardEgresses(t *testing.T) {
	template := directAccessTemplate{Outbounds: []map[string]any{
		{"tag": "mapped", "protocol": "wireguard"},
		{"tag": "unused-backup", "protocol": "wireguard"},
		{"tag": "direct", "protocol": "freedom"},
		{"tag": "mapped", "protocol": "wireguard"},
	}}
	tags := directAccessConfiguredWireGuardTags(template)
	if len(tags) != 2 || tags[0] != "mapped" || tags[1] != "unused-backup" {
		t.Fatalf("manual tags = %#v", tags)
	}
}

func TestDirectAccessSuggestionsRequireFreshPrimaryEvidence(t *testing.T) {
	now := time.Now().UnixMilli()
	status := &DirectAccessStatus{
		Locations: []DirectAccessLocation{{
			InboundTag: "in-de",
			Label:      "Operator location",
			Enabled:    true,
			Route:      DirectAccessRoute{Kind: "fixed", OutboundTag: "primary", UsesWireGuard: true},
			Health:     &DirectAccessHealth{CheckedAt: now - int64(directAccessSuggestionEvidenceMaxAge/time.Millisecond) - 1, Success: true, EgressIP: "198.51.100.1", CountryCode: "DE"},
		}},
		WireGuardEgresses: []DirectAccessEgress{{Tag: "backup", Health: &DirectAccessHealth{CheckedAt: now, Success: true, EgressIP: "198.51.100.2", CountryCode: "DE"}}},
	}
	suggestions := buildDirectAccessFailoverSuggestions(status, now)
	if len(suggestions) != 1 || suggestions[0].State != "needs-primary-evidence" || len(suggestions[0].Candidates) != 0 {
		t.Fatalf("stale suggestion = %#v", suggestions)
	}
}
