package smartdns

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// SanitizeProfileFilename returns a safe filename label containing only ASCII
// letters, digits, hyphens, and underscores.
func SanitizeProfileFilename(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "client"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

// DeterministicUUID builds a stable RFC 4122-shaped UUID from namespace and key.
func DeterministicUUID(namespace, key string) string {
	sum := sha256.Sum256([]byte(namespace + ":" + key))
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x",
		sum[0:4],
		sum[4:6],
		sum[6:8],
		sum[8:10],
		sum[10:16],
	)
}

func xmlEsc(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// GenerateMobileConfig returns an Apple Configuration Profile (.mobileconfig) XML
// document configuring encrypted DNS (DoH, plus optional DoT ServerName when enabled)
// for iOS and macOS devices.
func GenerateMobileConfig(cfg *Config, client ClientEntry, fallbackOrigin string) ([]byte, string, error) {
	if cfg == nil {
		return nil, "", errors.New("smart dns config is required")
	}
	if strings.TrimSpace(client.Token) == "" {
		return nil, "", errors.New("client token is required")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.DoHBaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(fallbackOrigin), "/")
	}
	if baseURL == "" {
		return nil, "", errors.New("public DoH base URL is not configured")
	}
	dohURL := baseURL + "/dns-query/" + client.Token

	displayLabel := strings.TrimSpace(client.Name)
	if displayLabel == "" {
		displayLabel = "Client"
	}
	profileName := "PHOENIX Smart DNS — " + displayLabel
	dnsDisplayName := "PHOENIX Smart DNS (" + displayLabel + ")"
	profileID := "com.phoenix.smartdns." + SanitizeProfileFilename(client.Token)
	dnsPayloadID := profileID + ".dns"
	outerUUID := DeterministicUUID("phoenix-smartdns-profile", client.Token)
	dnsUUID := DeterministicUUID("phoenix-smartdns-payload", client.Token)

	var dotLines string
	if cfg.DoTEnabled && cfg.DoTBaseDomain != "" {
		serverName := client.Token + "." + strings.Trim(strings.ToLower(cfg.DoTBaseDomain), ".")
		dotLines = fmt.Sprintf(`				<key>ServerName</key>
				<string>%s</string>
`, xmlEsc(serverName))
	}

	doc := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>DNSSettings</key>
			<dict>
				<key>DNSProtocol</key>
				<string>HTTPS</string>
				<key>ServerURL</key>
				<string>%s</string>
%s			</dict>
			<key>OnDemandRules</key>
			<array>
				<dict>
					<key>Action</key>
					<string>Connect</string>
				</dict>
			</array>
			<key>PayloadDescription</key>
			<string>%s</string>
			<key>PayloadDisplayName</key>
			<string>%s</string>
			<key>PayloadIdentifier</key>
			<string>%s</string>
			<key>PayloadType</key>
			<string>com.apple.dnsSettings.managed</string>
			<key>PayloadUUID</key>
			<string>%s</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>
	</array>
	<key>PayloadDescription</key>
	<string>Configures encrypted DNS-over-HTTPS routing via PHOENIX Smart DNS.</string>
	<key>PayloadDisplayName</key>
	<string>%s</string>
	<key>PayloadIdentifier</key>
	<string>%s</string>
	<key>PayloadOrganization</key>
	<string>PHOENIX</string>
	<key>PayloadRemovalDisallowed</key>
	<false/>
	<key>PayloadType</key>
	<string>Configuration</string>
	<key>PayloadUUID</key>
	<string>%s</string>
	<key>PayloadVersion</key>
	<integer>1</integer>
</dict>
</plist>
`,
		xmlEsc(dohURL),
		dotLines,
		xmlEsc("Encrypted DNS-over-HTTPS profile for "+displayLabel),
		xmlEsc(dnsDisplayName),
		xmlEsc(dnsPayloadID),
		dnsUUID,
		xmlEsc(profileName),
		xmlEsc(profileID),
		outerUUID,
	)

	filename := fmt.Sprintf("phoenix-dns-%s.mobileconfig", SanitizeProfileFilename(displayLabel))
	return []byte(doc), filename, nil
}
