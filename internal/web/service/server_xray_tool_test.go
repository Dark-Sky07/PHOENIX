package service

import (
	"os"
	"strings"
	"testing"
)

func TestNewXrayLogScannerStartsAtCompleteRecentLine(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "access.log")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	content := strings.Repeat("old-record-", 16) + "\npartial-at-tail-start\nrecent-one\nrecent-two\n"
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		t.Fatal(err)
	}

	maxBytes := int64(len("ial-at-tail-start\nrecent-one\nrecent-two\n"))
	scanner, err := newXrayLogScanner(file, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(lines, ","), "recent-one,recent-two"; got != want {
		t.Fatalf("recent scanner lines = %q, want %q", got, want)
	}
}

func TestNormalizeLogCountRejectsUnsafeValues(t *testing.T) {
	if got, err := normalizeLogCount("10000"); err != nil || got != 10000 {
		t.Fatalf("normalizeLogCount valid maximum = (%d, %v)", got, err)
	}
	for _, raw := range []string{"0", "-1", "10001", "not-a-number"} {
		if _, err := normalizeLogCount(raw); err == nil {
			t.Errorf("unsafe log count was accepted: %q", raw)
		}
	}
}

func TestParseXrayToolFieldsAcceptsExpectedLabels(t *testing.T) {
	values, err := parseXrayToolFields("Private key: private-value\nPublic key: public-value\n", "Private key", "Public key")
	if err != nil {
		t.Fatalf("parseXrayToolFields: %v", err)
	}
	if values["privatekey"] != "private-value" || values["publickey"] != "public-value" {
		t.Fatalf("unexpected parsed fields: %#v", values)
	}
}

func TestParseXrayToolFieldsAcceptsCurrentX25519Labels(t *testing.T) {
	// Xray v26.11.9 prints this exact shape for `xray x25519`. Password is
	// its historical name for the X25519 public key, not a separate secret.
	output := "PrivateKey: private-value\nPassword (PublicKey): public-value\nHash32: hash-value\n"
	values, err := parseXrayToolFields(output, "Private key", "Public key")
	if err != nil {
		t.Fatalf("parseXrayToolFields: %v", err)
	}
	if values["privatekey"] != "private-value" || values["publickey"] != "public-value" {
		t.Fatalf("unexpected parsed fields: %#v", values)
	}
}

func TestParseXrayToolFieldsRejectsMalformedOutput(t *testing.T) {
	for _, output := range []string{"", "Private key: only-one\n", "unstructured output\n"} {
		if _, err := parseXrayToolFields(output, "Private key", "Public key"); err == nil {
			t.Errorf("malformed Xray helper output accepted: %q", output)
		}
	}
}
