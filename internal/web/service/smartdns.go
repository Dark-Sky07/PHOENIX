package service

import (
	"encoding/json"

	"github.com/Dark-Sky07/phoenix/internal/smartdns"
)

const smartDnsSettingKey = "smartDnsConfig"

// SmartDnsService persists Smart DNS configuration via SettingService (JSON)
// with zero breaking schema migrations and keeps smartdns.DefaultManager in sync.
type SmartDnsService struct {
	settingService SettingService
}

// GetConfig loads the persisted Smart DNS config, returning safe disabled defaults if unset.
func (s *SmartDnsService) GetConfig() (smartdns.Config, error) {
	raw, err := s.settingService.getString(smartDnsSettingKey)
	if err != nil || raw == "" {
		cfg := smartdns.DefaultConfig()
		return cfg, nil
	}
	cfg := smartdns.DefaultConfig()
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return smartdns.DefaultConfig(), err
	}
	cfg.Normalize()
	return cfg, nil
}

// SaveConfig normalizes, persists, and live-reloads the Smart DNS engine.
func (s *SmartDnsService) SaveConfig(cfg smartdns.Config) (smartdns.Config, error) {
	cfg.Normalize()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	if err := s.settingService.setString(smartDnsSettingKey, string(raw)); err != nil {
		return cfg, err
	}
	if err := smartdns.DefaultManager.Reload(cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// PersistClientDDNS saves a client's updated DDNS IP without restarting active listeners.
func (s *SmartDnsService) PersistClientDDNS(token, ip string, updatedAt int64) error {
	cfg, err := s.GetConfig()
	if err != nil {
		return err
	}
	updated := false
	for i := range cfg.Clients {
		if cfg.Clients[i].Token == token {
			cfg.Clients[i].DDNSIP = ip
			cfg.Clients[i].DDNSUpdatedAt = updatedAt
			updated = true
			break
		}
	}
	if !updated {
		return nil
	}
	cfg.Normalize()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.settingService.setString(smartDnsSettingKey, string(raw))
}

// StartSmartDnsFromSettings loads persisted config and starts listeners only if enabled.
func StartSmartDnsFromSettings() error {
	svc := &SmartDnsService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		return err
	}
	return smartdns.DefaultManager.Reload(cfg)
}
