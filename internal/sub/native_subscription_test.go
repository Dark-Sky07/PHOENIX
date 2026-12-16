package sub

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/singbox"
)

func nativeSubscriptionSettings(protocol model.Protocol, email, password string) string {
	settings := map[string]any{
		"clients": []map[string]any{{"email": email, "password": password, "enable": true}},
	}
	switch protocol {
	case model.AnyTLS:
		settings["certificate"] = map[string]any{"source": "panel"}
	case model.Naive:
		settings["certificate"] = map[string]any{"source": "panel"}
		settings["network"] = "udp"
	case model.ShadowTLS:
		settings["coverCertificate"] = map[string]any{"source": "panel"}
		settings["version"] = 3
	}
	encoded, _ := json.Marshal(settings)
	return string(encoded)
}

func seedNativeSubscriptionInbound(t *testing.T, subID string, protocol model.Protocol, tag, email, password string, port int) *model.Inbound {
	t.Helper()
	inbound := &model.Inbound{
		Tag:      tag,
		Remark:   tag,
		Enable:   true,
		Port:     port,
		Protocol: protocol,
		Settings: nativeSubscriptionSettings(protocol, email, password),
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create %s inbound: %v", protocol, err)
	}
	record := &model.ClientRecord{
		Email: email,
		SubID: subID,
		// Deliberately stale: subscriptions must take the sidecar credential,
		// not this canonical metadata copy.
		Password: "canonical-stale-password",
		Enable:   true,
	}
	seedSubClient(t, inbound, record)
	return inbound
}

func TestNativeSubscriptions_UseCanonicalMetadataAndSidecarCredentials(t *testing.T) {
	initSubDB(t)
	const subID = "native-sub"
	seedNativeSubscriptionInbound(t, subID, model.AnyTLS, "any-native", "any@example.test", "any:secret@value", 9443)
	seedNativeSubscriptionInbound(t, subID, model.Naive, "naive-native", "naive@example.test", "naive:secret@value", 9444)
	seedNativeSubscriptionInbound(t, subID, model.ShadowTLS, "shadow-native", "shadow@example.test", "shadow:secret@value", 9445)

	svc := NewSubService(false, "-ie")
	links, emails, _, _, err := svc.GetSubs(subID, "sub.example.test")
	if err != nil {
		t.Fatalf("GetSubs: %v", err)
	}
	if len(links) != 2 || len(emails) != 2 {
		t.Fatalf("text subscription = links %#v emails %#v; want AnyTLS and Naive only", links, emails)
	}
	joined := strings.Join(links, "\n")
	if !strings.Contains(joined, "anytls://any%3Asecret%40value@sub.example.test:9443") {
		t.Fatalf("AnyTLS URI omitted/failed to escape sidecar password: %q", joined)
	}
	if !strings.Contains(joined, "naive+quic://naive%40example.test:naive%3Asecret%40value@sub.example.test:9444") {
		t.Fatalf("Naive URI omitted/failed to escape sidecar credentials: %q", joined)
	}
	if strings.Contains(joined, "canonical-stale-password") || strings.Contains(joined, "shadowtls://") {
		t.Fatalf("text subscription leaked stale credentials or unsafe ShadowTLS URI: %q", joined)
	}
}

func TestNativeSingboxSubscription_UsesSupportedOutboundContracts(t *testing.T) {
	initSubDB(t)
	const subID = "native-singbox-sub"
	seedNativeSubscriptionInbound(t, subID, model.AnyTLS, "any-native-sb", "any-sb@example.test", "any-sb-password", 9443)
	seedNativeSubscriptionInbound(t, subID, model.Naive, "naive-native-sb", "naive-sb@example.test", "naive-sb-password", 9444)
	seedNativeSubscriptionInbound(t, subID, model.ShadowTLS, "shadow-native-sb", "shadow-sb@example.test", "shadow-sb-password", 9445)

	body, _, err := NewSubSingboxService(NewSubService(false, "-ie")).GetSingbox(subID, "sub.example.test")
	if err != nil {
		t.Fatalf("GetSingbox: %v", err)
	}
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("decode sing-box subscription: %v\n%s", err, body)
	}
	if len(doc.Outbounds) != 4 {
		t.Fatalf("outbound count = %d, want AnyTLS + Naive + ShadowTLS pair\n%s", len(doc.Outbounds), body)
	}

	byType := map[string][]map[string]any{}
	for _, outbound := range doc.Outbounds {
		typ, _ := outbound["type"].(string)
		byType[typ] = append(byType[typ], outbound)
	}
	if out := byType["anytls"]; len(out) != 1 || out[0]["password"] != "any-sb-password" {
		t.Fatalf("AnyTLS outbound = %#v", out)
	}
	if out := byType["naive"]; len(out) != 1 || out[0]["username"] != "naive-sb@example.test" || out[0]["quic"] != true {
		t.Fatalf("Naive outbound = %#v", out)
	}
	if out := byType["shadowtls"]; len(out) != 1 || out[0]["version"] != float64(3) || out[0]["password"] != "shadow-sb-password" {
		t.Fatalf("ShadowTLS transport outbound = %#v", out)
	}
	if out := byType["shadowsocks"]; len(out) != 1 || out[0]["method"] != singbox.ShadowTLSInnerShadowsocksMethod || out[0]["detour"] == "" {
		t.Fatalf("ShadowTLS payload outbound = %#v", out)
	}
}
