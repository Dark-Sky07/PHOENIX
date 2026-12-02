package service

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/nativeprotocol"
)

type ManagedCertificateMaterial struct{ CertFile, KeyFile, ServerName string }

func ResolveManagedCertificate(ref nativeprotocol.CertificateRef) (ManagedCertificateMaterial, error) {
	ref, err := nativeprotocol.NormalizeCertificateRef(ref)
	if err != nil {
		return ManagedCertificateMaterial{}, err
	}
	var certFile, keyFile string
	switch ref.Source {
	case "panel":
		settings := SettingService{}
		certFile, err = settings.GetCertFile()
		if err != nil {
			return ManagedCertificateMaterial{}, err
		}
		keyFile, err = settings.GetKeyFile()
		if err != nil {
			return ManagedCertificateMaterial{}, err
		}
	case "dns_profile":
		var profile model.DNSCertificateProfile
		if err := database.GetDB().Where("id = ? AND enabled = ?", ref.DNSProfileID, true).First(&profile).Error; err != nil {
			return ManagedCertificateMaterial{}, fmt.Errorf("selected DNS certificate profile is unavailable: %w", err)
		}
		certFile = filepath.Join(CertDir(), "dns", fmt.Sprintf("profile-%d", profile.ID), "fullchain.pem")
		keyFile = filepath.Join(CertDir(), "dns", fmt.Sprintf("profile-%d", profile.ID), "privkey.pem")
	}
	name, err := managedCertificateName(certFile)
	if err != nil {
		return ManagedCertificateMaterial{}, err
	}
	if _, err := os.Stat(keyFile); err != nil {
		return ManagedCertificateMaterial{}, fmt.Errorf("managed certificate key is unavailable: %w", err)
	}
	return ManagedCertificateMaterial{CertFile: certFile, KeyFile: keyFile, ServerName: name}, nil
}

func managedCertificateName(certFile string) (string, error) {
	pemBytes, err := os.ReadFile(certFile)
	if err != nil {
		return "", fmt.Errorf("managed certificate is unavailable: %w", err)
	}
	for rest := pemBytes; len(rest) > 0; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", err
		}
		for _, candidate := range append(append([]string(nil), cert.DNSNames...), cert.Subject.CommonName) {
			if name, e := nativeprotocol.ConcreteDNSName(strings.TrimSpace(candidate)); e == nil {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("managed certificate has no concrete DNS SAN")
}
