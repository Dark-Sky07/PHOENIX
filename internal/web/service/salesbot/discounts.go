package salesbot

import (
	"errors"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

const (
	DiscountTypePercent = "percent"
	DiscountTypeFixed   = "fixed"
)

func normalizeDiscountCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func validateDiscountInput(d model.SalesDiscountCode) (model.SalesDiscountCode, error) {
	d.Code = normalizeDiscountCode(d.Code)
	d.DiscountType = strings.ToLower(strings.TrimSpace(d.DiscountType))
	if d.Code == "" || d.Value < 0 || d.MinOrderAmount < 0 || d.MaxUses < 0 {
		return d, ErrInvalidAmount
	}
	if d.DiscountType != DiscountTypePercent && d.DiscountType != DiscountTypeFixed {
		return d, ErrDiscountInvalid
	}
	if d.DiscountType == DiscountTypePercent && d.Value > 100 {
		return d, ErrInvalidAmount
	}
	return d, nil
}

// ComputeDiscount calculates the discount amount and final payable amount clamped >= 0.
func ComputeDiscount(orderAmount int64, discountType string, value int64) (discount int64, finalAmount int64) {
	if orderAmount <= 0 || value <= 0 {
		if orderAmount < 0 {
			return 0, 0
		}
		return 0, orderAmount
	}
	switch discountType {
	case DiscountTypePercent:
		if value > 100 {
			value = 100
		}
		discount = (orderAmount * value) / 100
	case DiscountTypeFixed:
		discount = value
	default:
		return 0, orderAmount
	}
	if discount > orderAmount {
		discount = orderAmount
	}
	return discount, orderAmount - discount
}

func (s *SalesBotService) ListDiscounts(resellerID int) ([]model.SalesDiscountCode, error) {
	var list []model.SalesDiscountCode
	return list, database.GetDB().Where("reseller_id = ?", resellerID).Order("id DESC").Find(&list).Error
}

func (s *SalesBotService) CreateDiscount(resellerID int, d model.SalesDiscountCode) (*model.SalesDiscountCode, error) {
	d, err := validateDiscountInput(d)
	if err != nil {
		return nil, err
	}
	d.Id = 0
	d.ResellerID = resellerID
	d.UsedCount = 0
	return &d, database.GetDB().Create(&d).Error
}

func (s *SalesBotService) UpdateDiscount(resellerID int, id int, d model.SalesDiscountCode) (*model.SalesDiscountCode, error) {
	d, err := validateDiscountInput(d)
	if err != nil {
		return nil, err
	}
	db := database.GetDB()
	var existing model.SalesDiscountCode
	if err := db.Where("id = ? AND reseller_id = ?", id, resellerID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	existing.Code = d.Code
	existing.DiscountType = d.DiscountType
	existing.Value = d.Value
	existing.MinOrderAmount = d.MinOrderAmount
	existing.MaxUses = d.MaxUses
	existing.ExpiresAt = d.ExpiresAt
	existing.Enabled = d.Enabled
	return &existing, db.Save(&existing).Error
}

func (s *SalesBotService) DeleteDiscount(resellerID int, id int) error {
	res := database.GetDB().Where("id = ? AND reseller_id = ?", id, resellerID).Delete(&model.SalesDiscountCode{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ValidateAndRedeemDiscount atomically validates a reseller-scoped discount code and
// increments its UsedCount inside a database transaction so MaxUses cannot be exceeded.
func (s *SalesBotService) ValidateAndRedeemDiscount(resellerID int, code string, orderAmount int64) (discount int64, finalAmount int64, err error) {
	norm := normalizeDiscountCode(code)
	if norm == "" {
		return 0, 0, ErrDiscountInvalid
	}
	if orderAmount < 0 {
		return 0, 0, ErrInvalidAmount
	}
	now := time.Now().UnixMilli()
	err = database.GetDB().Transaction(func(tx *gorm.DB) error {
		var d model.SalesDiscountCode
		if qErr := tx.Where("reseller_id = ? AND code = ?", resellerID, norm).First(&d).Error; qErr != nil {
			if errors.Is(qErr, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return qErr
		}
		if !d.Enabled {
			return ErrDiscountInvalid
		}
		if d.ExpiresAt > 0 && now > d.ExpiresAt {
			return ErrDiscountExpired
		}
		if d.MinOrderAmount > 0 && orderAmount < d.MinOrderAmount {
			return ErrDiscountMinOrder
		}
		if d.MaxUses > 0 && d.UsedCount >= d.MaxUses {
			return ErrDiscountMaxUses
		}
		upd := tx.Model(&model.SalesDiscountCode{}).
			Where("id = ? AND reseller_id = ? AND enabled = ?", d.Id, resellerID, true)
		if d.MaxUses > 0 {
			upd = upd.Where("used_count < ?", d.MaxUses)
		}
		res := upd.Update("used_count", gorm.Expr("used_count + 1"))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrDiscountMaxUses
		}
		discount, finalAmount = ComputeDiscount(orderAmount, d.DiscountType, d.Value)
		return nil
	})
	return discount, finalAmount, err
}
