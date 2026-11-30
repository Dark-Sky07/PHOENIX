// Package singbox owns PHOENIX's closed native-protocol sidecar contract.
package singbox

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/nativeprotocol"
)

const (
	ProtocolShadowTLS = model.ShadowTLS
	ProtocolAnyTLS    = model.AnyTLS
	ProtocolNaive     = model.Naive
)

var managedTag = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type Client struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Enable   bool   `json:"enable"`
}

type Settings struct {
	Certificate      nativeprotocol.CertificateRef `json:"certificate,omitempty"`
	CoverCertificate nativeprotocol.CertificateRef `json:"coverCertificate,omitempty"`
	Network          string                        `json:"network,omitempty"`
	Version          int                           `json:"version,omitempty"`
	Clients          []Client                      `json:"clients"`
}

type Instance struct {
	ID        int
	Tag       string
	Protocol  model.Protocol
	Listen    string
	Port      int
	Settings  Settings
	CertFile  string
	KeyFile   string
	CoverHost string
}

func IsNative(protocol model.Protocol) bool {
	return protocol == ProtocolAnyTLS || protocol == ProtocolNaive || protocol == ProtocolShadowTLS
}

func validEmail(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 320 {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || unicode.IsControl(r) || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// ParseSettings accepts the closed persisted representation. Unlike generic
// inbound settings it rejects every unknown JSON field, which prevents a panel
// payload from becoming arbitrary sing-box configuration.
func ParseSettings(protocol model.Protocol, raw string) (Settings, error) {
	if runtime.GOOS != "linux" {
		return Settings{}, fmt.Errorf("managed native protocols are supported only on Linux")
	}
	if !IsNative(protocol) {
		return Settings{}, fmt.Errorf("unsupported managed native protocol")
	}
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	var settings Settings
	if err := dec.Decode(&settings); err != nil {
		return Settings{}, fmt.Errorf("invalid managed native settings: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Settings{}, fmt.Errorf("invalid managed native settings trailing JSON")
	}
	return validateSettings(protocol, settings)
}

// NormalizeSettings accepts the panel's generic client-shaped entries only at
// the mutation boundary, then emits the closed persisted representation. The
// top-level settings object remains strict. This lets existing generic client
// operations carry their bookkeeping fields without allowing any of them to
// leak into the sidecar config.
func NormalizeSettings(protocol model.Protocol, raw string) (string, Settings, error) {
	if runtime.GOOS != "linux" {
		return "", Settings{}, fmt.Errorf("managed native protocols are supported only on Linux")
	}
	if !IsNative(protocol) {
		return "", Settings{}, fmt.Errorf("unsupported managed native protocol")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var top map[string]json.RawMessage
	if err := dec.Decode(&top); err != nil || top == nil {
		if err == nil {
			err = fmt.Errorf("settings must be an object")
		}
		return "", Settings{}, fmt.Errorf("invalid managed native settings: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return "", Settings{}, fmt.Errorf("invalid managed native settings trailing JSON")
	}
	for key := range top {
		switch key {
		case "certificate", "coverCertificate", "network", "version", "clients":
		default:
			return "", Settings{}, fmt.Errorf("unsupported managed native setting %q", key)
		}
	}

	var settings Settings
	if value, ok := top["certificate"]; ok {
		if err := decodeOne(value, &settings.Certificate); err != nil {
			return "", Settings{}, fmt.Errorf("invalid managed certificate selector: %w", err)
		}
	}
	if value, ok := top["coverCertificate"]; ok {
		if err := decodeOne(value, &settings.CoverCertificate); err != nil {
			return "", Settings{}, fmt.Errorf("invalid managed cover certificate selector: %w", err)
		}
	}
	if value, ok := top["network"]; ok {
		if err := decodeOne(value, &settings.Network); err != nil {
			return "", Settings{}, fmt.Errorf("invalid managed native network: %w", err)
		}
	}
	if value, ok := top["version"]; ok {
		if err := decodeOne(value, &settings.Version); err != nil {
			return "", Settings{}, fmt.Errorf("invalid managed native version: %w", err)
		}
	}
	clients, ok := top["clients"]
	if !ok {
		return "", Settings{}, fmt.Errorf("managed native inbound requires clients")
	}
	if err := decodeNativeClients(clients, &settings.Clients); err != nil {
		return "", Settings{}, err
	}
	settings, err := validateSettings(protocol, settings)
	if err != nil {
		return "", Settings{}, err
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return "", Settings{}, err
	}
	return string(encoded), settings, nil
}

func decodeOne(raw json.RawMessage, destination any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(destination); err != nil {
		return err
	}
	return nil
}

func decodeNativeClients(raw json.RawMessage, destination *[]Client) error {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("invalid managed native clients: %w", err)
	}
	clients := make([]Client, 0, len(entries))
	for _, entry := range entries {
		// Individual entries intentionally use a permissive envelope. Generic
		// client bookkeeping is not a sidecar option and is dropped below.
		var value struct {
			Email    string `json:"email"`
			Password string `json:"password"`
			Enable   bool   `json:"enable"`
		}
		if err := json.Unmarshal(entry, &value); err != nil {
			return fmt.Errorf("invalid managed native client: %w", err)
		}
		clients = append(clients, Client{Email: value.Email, Password: value.Password, Enable: value.Enable})
	}
	*destination = clients
	return nil
}

func validateSettings(protocol model.Protocol, settings Settings) (Settings, error) {
	if len(settings.Clients) == 0 {
		return Settings{}, fmt.Errorf("managed native inbound requires at least one client")
	}
	seen := map[string]struct{}{}
	enabled := 0
	for i := range settings.Clients {
		settings.Clients[i].Email = strings.TrimSpace(settings.Clients[i].Email)
		if !validEmail(settings.Clients[i].Email) || strings.TrimSpace(settings.Clients[i].Password) == "" || len(settings.Clients[i].Password) > 4096 {
			return Settings{}, fmt.Errorf("invalid managed native client")
		}
		key := strings.ToLower(settings.Clients[i].Email)
		if _, ok := seen[key]; ok {
			return Settings{}, fmt.Errorf("duplicate managed native client email")
		}
		seen[key] = struct{}{}
		if settings.Clients[i].Enable {
			enabled++
		}
	}
	if enabled == 0 {
		return Settings{}, fmt.Errorf("managed native inbound requires an enabled client")
	}

	switch protocol {
	case ProtocolAnyTLS:
		ref, err := nativeprotocol.NormalizeCertificateRef(settings.Certificate)
		if err != nil || settings.CoverCertificate.Source != "" || settings.Network != "" || settings.Version != 0 {
			return Settings{}, fmt.Errorf("invalid AnyTLS settings")
		}
		settings.Certificate = ref
	case ProtocolNaive:
		ref, err := nativeprotocol.NormalizeCertificateRef(settings.Certificate)
		settings.Network = strings.ToLower(strings.TrimSpace(settings.Network))
		if err != nil || settings.CoverCertificate.Source != "" || settings.Version != 0 || (settings.Network != "tcp" && settings.Network != "udp") {
			return Settings{}, fmt.Errorf("invalid Naive settings")
		}
		settings.Certificate = ref
	case ProtocolShadowTLS:
		ref, err := nativeprotocol.NormalizeCertificateRef(settings.CoverCertificate)
		if err != nil || settings.Certificate.Source != "" || settings.Network != "" || settings.Version != 3 {
			return Settings{}, fmt.Errorf("invalid ShadowTLS settings")
		}
		settings.CoverCertificate = ref
	default:
		return Settings{}, fmt.Errorf("unsupported managed native protocol")
	}
	return settings, nil
}

func (instance Instance) Validate() error {
	if instance.ID <= 0 || !IsNative(instance.Protocol) || !managedTag.MatchString(instance.Tag) {
		return fmt.Errorf("invalid managed native inbound")
	}
	if instance.Port < 1 || instance.Port > 65535 || instance.Port == APIPort || instance.Port == ShadowTLSCoverPort {
		return fmt.Errorf("invalid managed native inbound port")
	}
	if net.ParseIP(instance.Listen) == nil {
		return fmt.Errorf("managed native inbound listen address must be an IP")
	}
	if strings.TrimSpace(instance.CertFile) == "" || strings.TrimSpace(instance.KeyFile) == "" {
		return fmt.Errorf("selected managed certificate material is unavailable")
	}
	if _, err := validateSettings(instance.Protocol, instance.Settings); err != nil {
		return err
	}
	if instance.Protocol == ProtocolShadowTLS {
		if _, err := nativeprotocol.ConcreteDNSName(instance.CoverHost); err != nil {
			return err
		}
	}
	return nil
}

func NewInstance(inbound *model.Inbound, certFile, keyFile, coverHost string) (Instance, error) {
	if inbound == nil {
		return Instance{}, fmt.Errorf("invalid managed native inbound")
	}
	settings, err := ParseSettings(inbound.Protocol, inbound.Settings)
	if err != nil {
		return Instance{}, err
	}
	instance := Instance{
		ID:       inbound.Id,
		Tag:      inbound.Tag,
		Protocol: inbound.Protocol,
		Listen:   inbound.Listen,
		Port:     inbound.Port,
		Settings: settings,
		CertFile: certFile,
		KeyFile:  keyFile,
	}
	if instance.Listen == "" {
		instance.Listen = "0.0.0.0"
	}
	if inbound.Protocol == ProtocolShadowTLS {
		name, err := nativeprotocol.ConcreteDNSName(coverHost)
		if err != nil {
			return Instance{}, err
		}
		instance.CoverHost = name
	}
	if err := instance.Validate(); err != nil {
		return Instance{}, err
	}
	return instance, nil
}
