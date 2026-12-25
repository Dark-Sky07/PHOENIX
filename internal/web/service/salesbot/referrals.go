package salesbot

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

// ReferralSummary reports reseller-scoped referral program metrics.
type ReferralSummary struct {
	BonusAmount     int64                 `json:"bonusAmount"`
	Enabled         bool                  `json:"enabled"`
	TotalReferred   int64                 `json:"totalReferred"`
	TotalRewarded   int64                 `json:"totalRewarded"`
	RecentReferrers []model.SalesCustomer `json:"recentReferrers"`
}

func generateReferralCode(resellerID int, tgUserID int64) string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("R%d-%X", resellerID, b) + fmt.Sprintf("%X", tgUserID%0xFF)
}

func (s *SalesBotService) EnsureReferralCode(resellerID int, customerID int) (string, error) {
	db := database.GetDB()
	var cust model.SalesCustomer
	if err := db.Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrNotFound
		}
		return "", err
	}
	if cust.ReferralCode != "" {
		return cust.ReferralCode, nil
	}
	code := generateReferralCode(resellerID, cust.TelegramUserID)
	var buf [2]byte
	if _, err := rand.Read(buf[:]); err == nil {
		code = code + strings.ToUpper(hex.EncodeToString(buf[:]))
	}
	if err := db.Model(&model.SalesCustomer{}).Where("id = ? AND reseller_id = ?", customerID, resellerID).Update("referral_code", code).Error; err != nil {
		return "", err
	}
	return code, nil
}

// BindReferral links a customer to a referrer within the same reseller tenant.
// Self-referrals and re-binding an already-referred customer are rejected.
func (s *SalesBotService) BindReferral(resellerID int, customerID int, referralCode string) error {
	code := strings.ToUpper(strings.TrimSpace(referralCode))
	if code == "" {
		return ErrNotFound
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var cust model.SalesCustomer
		if err := tx.Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if cust.ReferredByCustomerID > 0 {
			return ErrReferralAlreadySet
		}
		var referrer model.SalesCustomer
		if err := tx.Where("reseller_id = ? AND referral_code = ?", resellerID, code).First(&referrer).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if referrer.Id == cust.Id {
			return ErrSelfReferral
		}
		res := tx.Model(&model.SalesCustomer{}).
			Where("id = ? AND reseller_id = ? AND referred_by_customer_id = 0", cust.Id, resellerID).
			Update("referred_by_customer_id", referrer.Id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrReferralAlreadySet
		}
		return nil
	})
}

// creditReferralBonusIfFirstPaidOrderTx atomically rewards the referrer once on the
// referred customer's first approved paid order. It is strictly idempotent.
func creditReferralBonusIfFirstPaidOrderTx(tx *gorm.DB, resellerID int, customerID int, orderID int) error {
	var cfg model.ResellerBotConfig
	if err := tx.Where("reseller_id = ?", resellerID).First(&cfg).Error; err != nil || cfg.ReferralBonusAmount <= 0 {
		return nil
	}
	var cust model.SalesCustomer
	if err := tx.Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
		return nil
	}
	if cust.ReferredByCustomerID <= 0 || cust.ReferralRewarded {
		return nil
	}
	res := tx.Model(&model.SalesCustomer{}).
		Where("id = ? AND reseller_id = ? AND referral_rewarded = ?", cust.Id, resellerID, false).
		Update("referral_rewarded", true)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return nil
	}
	_, _, err := adjustWalletTx(tx, resellerID, cust.ReferredByCustomerID, cfg.ReferralBonusAmount, "referral bonus", orderID)
	return err
}

func (s *SalesBotService) GetReferralSummary(resellerID int) (*ReferralSummary, error) {
	db := database.GetDB()
	cfg, err := s.GetConfig(resellerID)
	if err != nil {
		return nil, err
	}
	summary := &ReferralSummary{
		BonusAmount: cfg.ReferralBonusAmount,
		Enabled:     cfg.ReferralBonusAmount > 0,
	}
	if err := db.Model(&model.SalesCustomer{}).Where("reseller_id = ? AND referred_by_customer_id > 0", resellerID).Count(&summary.TotalReferred).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.SalesCustomer{}).Where("reseller_id = ? AND referral_rewarded = ?", resellerID, true).Count(&summary.TotalRewarded).Error; err != nil {
		return nil, err
	}
	if err := db.Where("reseller_id = ? AND referral_code <> ''", resellerID).Order("id DESC").Limit(50).Find(&summary.RecentReferrers).Error; err != nil {
		return nil, err
	}
	return summary, nil
}
