package salesbot

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

const (
	WarningKindExpiry  = "expiry"
	WarningKindTraffic = "traffic"
)

// MyServiceItem summarizes a buyer's purchased or active service for the "My Services" menu.
type MyServiceItem struct {
	OrderID         int    `json:"orderId"`
	PlanID          int    `json:"planId"`
	Type            string `json:"type"`
	Status          string `json:"status"`
	ClientEmail     string `json:"clientEmail"`
	Amount          int64  `json:"amount"`
	SubscriptionURL string `json:"subscriptionUrl"`
	QRPayload       string `json:"qrPayload"`
	CreatedAt       int64  `json:"createdAt"`
}

// ShouldSendWarning reports whether a given warning has not yet been sent.
func (s *SalesBotService) ShouldSendWarning(resellerID int, customerID int, clientEmail string, kind string, thresholdKey string) bool {
	var count int64
	err := database.GetDB().Model(&model.SalesNotificationLog{}).
		Where("reseller_id = ? AND customer_id = ? AND client_email = ? AND kind = ? AND threshold_key = ?",
			resellerID, customerID, strings.TrimSpace(clientEmail), strings.TrimSpace(kind), strings.TrimSpace(thresholdKey)).
		Count(&count).Error
	if err != nil {
		return false
	}
	return count == 0
}

// MarkWarningSent records a sent warning idempotently so buyers are not spammed.
func (s *SalesBotService) MarkWarningSent(resellerID int, customerID int, clientEmail string, kind string, thresholdKey string) error {
	rec := model.SalesNotificationLog{
		ResellerID:   resellerID,
		CustomerID:   customerID,
		ClientEmail:  strings.TrimSpace(clientEmail),
		Kind:         strings.TrimSpace(kind),
		ThresholdKey: strings.TrimSpace(thresholdKey),
	}
	return database.GetDB().Create(&rec).Error
}

// CreateRenewalOrder creates a one-click renewal order for an existing plan.
// When payFromWallet is true, it atomically debits the wallet and marks the order approved.
func (s *SalesBotService) CreateRenewalOrder(resellerID int, customerID int, planID int, clientEmail string, payFromWallet bool) (*model.SalesOrder, error) {
	var order *model.SalesOrder
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var plan model.SalesPlan
		if err := tx.Where("id = ? AND reseller_id = ?", planID, resellerID).First(&plan).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		status := OrderStatusPendingPayment
		note := "one-click renewal"
		if payFromWallet && plan.Price > 0 {
			if _, _, err := adjustWalletTx(tx, resellerID, customerID, -plan.Price, "renewal paid from wallet", 0); err != nil {
				return err
			}
			status = OrderStatusApproved
			note = "renewal paid from wallet"
		}
		o := model.SalesOrder{
			ResellerID:  resellerID,
			CustomerID:  customerID,
			PlanID:      plan.Id,
			Type:        OrderTypeRenewal,
			Amount:      plan.Price,
			Status:      status,
			ClientEmail: strings.TrimSpace(clientEmail),
			Note:        note,
		}
		if err := tx.Create(&o).Error; err != nil {
			return err
		}
		if payFromWallet && plan.Price > 0 {
			if err := creditReferralBonusIfFirstPaidOrderTx(tx, resellerID, customerID, o.Id); err != nil {
				return err
			}
		}
		order = &o
		return nil
	})
	return order, err
}

// CreateTopupOrder creates an extra traffic/time top-up order using configured per-unit prices.
func (s *SalesBotService) CreateTopupOrder(resellerID int, customerID int, clientEmail string, extraGB int, extraDays int, payFromWallet bool) (*model.SalesOrder, error) {
	if extraGB < 0 || extraDays < 0 || (extraGB == 0 && extraDays == 0) {
		return nil, ErrInvalidAmount
	}
	var order *model.SalesOrder
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		cfg, err := s.GetConfig(resellerID)
		if err != nil {
			return err
		}
		amount := int64(extraGB)*cfg.ExtraTrafficPricePerGB + int64(extraDays)*cfg.ExtraDayPrice
		if amount < 0 {
			return ErrInvalidAmount
		}
		status := OrderStatusPendingPayment
		note := fmt.Sprintf("topup +%dGB +%dd", extraGB, extraDays)
		if payFromWallet && amount > 0 {
			if _, _, err := adjustWalletTx(tx, resellerID, customerID, -amount, note, 0); err != nil {
				return err
			}
			status = OrderStatusApproved
		}
		o := model.SalesOrder{
			ResellerID:  resellerID,
			CustomerID:  customerID,
			Type:        OrderTypeExtraTopup,
			Amount:      amount,
			Status:      status,
			ClientEmail: strings.TrimSpace(clientEmail),
			Note:        note,
		}
		if err := tx.Create(&o).Error; err != nil {
			return err
		}
		order = &o
		return nil
	})
	return order, err
}

// GetMyServices lists a buyer's services with subscription/QR placeholders for bot display.
func (s *SalesBotService) GetMyServices(resellerID int, customerID int, subBaseURL string) ([]MyServiceItem, error) {
	var orders []model.SalesOrder
	err := database.GetDB().
		Where("reseller_id = ? AND customer_id = ? AND type <> ?", resellerID, customerID, OrderTypeWalletTopup).
		Order("id DESC").
		Limit(50).
		Find(&orders).Error
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(subBaseURL), "/")
	items := make([]MyServiceItem, 0, len(orders))
	for _, o := range orders {
		subURL := ""
		if base != "" && o.ClientEmail != "" {
			subURL = fmt.Sprintf("%s/sub/%s", base, o.ClientEmail)
		}
		items = append(items, MyServiceItem{
			OrderID:         o.Id,
			PlanID:          o.PlanID,
			Type:            o.Type,
			Status:          o.Status,
			ClientEmail:     o.ClientEmail,
			Amount:          o.Amount,
			SubscriptionURL: subURL,
			QRPayload:       subURL,
			CreatedAt:       o.CreatedAt,
		})
	}
	return items, nil
}
