package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

var (
	// ErrDeviceLimitReached is returned when a subscription request carries a
	// new HWID and the client's device limit is already reached.
	ErrDeviceLimitReached = errors.New("device limit reached")
	// ErrDeviceBanned is returned when a subscription request carries a HWID
	// that has been explicitly banned for the client.
	ErrDeviceBanned = errors.New("device banned")
)

const hwidHashSaltPrefix = "phoenix-hwid-v1:"

// HashHwid computes a salted SHA-256 hex digest of a normalized email and HWID.
// Returns an empty string if either value is empty.
func HashHwid(email string, hwid string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	hwid = strings.TrimSpace(hwid)
	if email == "" || hwid == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(hwidHashSaltPrefix + email + ":" + hwid))
	return hex.EncodeToString(sum[:])
}

// ClientDeviceService tracks per-client device (HWID) registrations.
//
// Enforcement model:
//   - Clients with limitDevice <= 0 never track or restrict devices.
//   - A request carrying a known HWID just refreshes last_seen (zero-count update).
//   - A request carrying a new HWID registers it only when free slots remain.
//   - When the limit is reached, ErrDeviceLimitReached is returned and the
//     subscription request must be denied as a whole (link-layer denials are
//     ambiguous and device-unfriendly).
type ClientDeviceService struct{}

// RegisterDevice records a device access for the given client email and HWID
// and enforces the client's device limit. limitDevice <= 0 means unlimited:
// no rows are written at all.
func (s *ClientDeviceService) RegisterDevice(email string, hwid string, limitDevice int, ip string, userAgent string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	hwid = strings.TrimSpace(hwid)
	if email == "" || hwid == "" {
		return nil
	}
	db := database.GetDB()
	hwidHash := HashHwid(email, hwid)
	now := time.Now().UnixMilli()
	var dev model.ClientDevice
	err := db.Where("email = ? AND hwid = ?", email, hwid).First(&dev).Error
	if err == nil && dev.Banned {
		return ErrDeviceBanned
	}
	if err == nil && limitDevice <= 0 {
		return nil
	}
	if err == nil {
		return db.Model(&model.ClientDevice{}).
			Where("email = ? AND hwid = ?", email, hwid).
			Updates(map[string]any{"last_seen_at": now, "ip": ip, "user_agent": userAgent}, "hwid_hash": hwidHash).Error
	}
	if limitDevice <= 0 {
		return nil
	}
	var count int64
	if err := db.Model(&model.ClientDevice{}).Where("email = ?", email).Count(&count).Error; err != nil {
		return err
	}
	if int(count) >= limitDevice {
		return ErrDeviceLimitReached
	}
	dev = model.ClientDevice{
		Email:      email,
		Hwid:       hwid,
		HwidHash:   hwidHash,
		IP:         ip,
		UserAgent:  userAgent,
		CreatedAt:  now,
		LastSeenAt: now,
	}
	return db.Create(&dev).Error
}

// GetDevices lists the registered devices for a client, newest first.
func (s *ClientDeviceService) GetDevices(email string) ([]model.ClientDevice, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var devices []model.ClientDevice
	err := database.GetDB().
		Where("email = ?", email).
		Order("last_seen_at DESC").
		Find(&devices).Error
	return devices, err
}

// RemoveDevice unregisters one HWID of a client. Returns false when nothing
// matched (already removed or wrong email/hwid pair).
func (s *ClientDeviceService) RemoveDevice(email string, hwid string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	hwid = strings.TrimSpace(hwid)
	if email == "" || hwid == "" {
		return false, nil
	}
	res := database.GetDB().
		Where("email = ? AND hwid = ?", email, hwid).
		Delete(&model.ClientDevice{})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// BanDevice marks a HWID as banned for a client, creating a banned tombstone
// row if it does not already exist. Reason is truncated to 255 characters.
func (s *ClientDeviceService) BanDevice(email string, hwid string, reason string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	hwid = strings.TrimSpace(hwid)
	if email == "" || hwid == "" {
		return false, nil
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 255 {
		reason = reason[:255]
	}
	db := database.GetDB()
	now := time.Now().UnixMilli()
	hwidHash := HashHwid(email, hwid)
	var dev model.ClientDevice
	err := db.Where("email = ? AND hwid = ?", email, hwid).First(&dev).Error
	if err == nil {
		res := db.Model(&model.ClientDevice{}).
			Where("email = ? AND hwid = ?", email, hwid).
			Updates(map[string]any{
				"banned":     true,
				"banned_at":  now,
				"ban_reason": reason,
				"hwid_hash":  hwidHash,
			})
		if res.Error != nil {
			return false, res.Error
		}
		return res.RowsAffected > 0, nil
	}
	dev = model.ClientDevice{
		Email:      email,
		Hwid:       hwid,
		HwidHash:   hwidHash,
		Banned:     true,
		BannedAt:   now,
		BanReason:  reason,
		CreatedAt:  now,
		LastSeenAt: now,
	}
	if err := db.Create(&dev).Error; err != nil {
		return false, err
	}
	return true, nil
}

// UnbanDevice clears the ban state on a client's HWID.
func (s *ClientDeviceService) UnbanDevice(email string, hwid string) (bool, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	hwid = strings.TrimSpace(hwid)
	if email == "" || hwid == "" {
		return false, nil
	}
	res := database.GetDB().Model(&model.ClientDevice{}).
		Where("email = ? AND hwid = ?", email, hwid).
		Updates(map[string]any{
			"banned":     false,
			"banned_at":  0,
			"ban_reason": "",
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ResetDevices deletes all device rows for a client and returns the count removed.
func (s *ClientDeviceService) ResetDevices(email string) (int64, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return 0, nil
	}
	res := database.GetDB().
		Where("email = ?", email).
		Delete(&model.ClientDevice{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// RemoveAllDevices clears every registered device of a client (used when the
// client's HWID limit is lowered or the client is recreated).
func (s *ClientDeviceService) RemoveAllDevices(email string) error {
	_, err := s.ResetDevices(email)
	return err
}
