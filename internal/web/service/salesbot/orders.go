package salesbot

import (
	"errors"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

func validOrderType(t string) bool {
	switch t {
	case OrderTypePurchase, OrderTypeRenewal, OrderTypeWalletTopup, OrderTypeTrial, OrderTypeExtraTopup:
		return true
	default:
		return false
	}
}

func (s *SalesBotService) CreateOrder(resellerID int, customerID int, planID int, orderType string, amount int64, note string) (*model.SalesOrder, error) {
	if !validOrderType(orderType) {
		return nil, ErrInvalidOrderType
	}
	if amount < 0 {
		return nil, ErrInvalidAmount
	}
	db := database.GetDB()
	var cust model.SalesCustomer
	if err := db.Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if planID > 0 {
		var plan model.SalesPlan
		if err := db.Where("id = ? AND reseller_id = ?", planID, resellerID).First(&plan).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrNotFound
			}
			return nil, err
		}
	}
	order := &model.SalesOrder{ResellerID: resellerID, CustomerID: customerID, PlanID: planID, Type: orderType, Amount: amount, Status: OrderStatusPendingPayment, Note: strings.TrimSpace(note)}
	return order, db.Create(order).Error
}

func (s *SalesBotService) SubmitReceipt(resellerID int, orderID int, receiptRef string) (*model.SalesOrder, error) {
	db := database.GetDB()
	res := db.Model(&model.SalesOrder{}).
		Where("id = ? AND reseller_id = ? AND status = ?", orderID, resellerID, OrderStatusPendingPayment).
		Updates(map[string]any{"status": OrderStatusPendingReview, "receipt_ref": strings.TrimSpace(receiptRef)})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		var existing model.SalesOrder
		if err := db.Where("id = ? AND reseller_id = ?", orderID, resellerID).First(&existing).Error; err != nil {
			return nil, ErrNotFound
		}
		return nil, ErrInvalidTransition
	}
	var order model.SalesOrder
	return &order, db.Where("id = ? AND reseller_id = ?", orderID, resellerID).First(&order).Error
}

func (s *SalesBotService) ListOrders(resellerID int, status string) ([]model.SalesOrder, error) {
	q := database.GetDB().Where("reseller_id = ?", resellerID)
	if st := strings.TrimSpace(status); st != "" {
		q = q.Where("status = ?", st)
	}
	var orders []model.SalesOrder
	return orders, q.Order("id DESC").Find(&orders).Error
}

func approveOrderTx(tx *gorm.DB, resellerID int, orderID int, note string) (*model.SalesOrder, error) {
	var order model.SalesOrder
	if err := tx.Where("id = ? AND reseller_id = ?", orderID, resellerID).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	updates := map[string]any{"status": OrderStatusApproved}
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		updates["note"] = trimmed
	}
	res := tx.Model(&model.SalesOrder{}).
		Where("id = ? AND reseller_id = ? AND status IN ?", orderID, resellerID, []string{OrderStatusPendingPayment, OrderStatusPendingReview}).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrInvalidTransition
	}
	if order.Type == OrderTypeWalletTopup && order.Amount > 0 {
		if _, _, err := adjustWalletTx(tx, resellerID, order.CustomerID, order.Amount, "wallet top-up approved", order.Id); err != nil {
			return nil, err
		}
	}
	if order.Type != OrderTypeTrial && order.Amount > 0 {
		if err := creditReferralBonusIfFirstPaidOrderTx(tx, resellerID, order.CustomerID, order.Id); err != nil {
			return nil, err
		}
	}
	order.Status = OrderStatusApproved
	return &order, nil
}

func (s *SalesBotService) ApproveOrder(resellerID int, orderID int, note string) (*model.SalesOrder, error) {
	var order *model.SalesOrder
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var txErr error
		order, txErr = approveOrderTx(tx, resellerID, orderID, note)
		return txErr
	})
	return order, err
}

func (s *SalesBotService) RejectOrder(resellerID int, orderID int, note string) (*model.SalesOrder, error) {
	db := database.GetDB()
	updates := map[string]any{"status": OrderStatusRejected}
	if trimmed := strings.TrimSpace(note); trimmed != "" {
		updates["note"] = trimmed
	}
	res := db.Model(&model.SalesOrder{}).
		Where("id = ? AND reseller_id = ? AND status IN ?", orderID, resellerID, []string{OrderStatusPendingPayment, OrderStatusPendingReview}).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		var existing model.SalesOrder
		if err := db.Where("id = ? AND reseller_id = ?", orderID, resellerID).First(&existing).Error; err != nil {
			return nil, ErrNotFound
		}
		return nil, ErrInvalidTransition
	}
	var order model.SalesOrder
	return &order, db.Where("id = ? AND reseller_id = ?", orderID, resellerID).First(&order).Error
}

func (s *SalesBotService) ClaimFreeTrial(resellerID int, tgUserID int64, username string) (*model.SalesOrder, *model.SalesCustomer, error) {
	var order model.SalesOrder
	var cust model.SalesCustomer
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var cfg model.ResellerBotConfig
		if err := tx.Where("reseller_id = ?", resellerID).First(&cfg).Error; err != nil || !cfg.FreeTrialEnabled {
			return ErrTrialDisabled
		}
		err := tx.Where("reseller_id = ? AND telegram_user_id = ?", resellerID, tgUserID).First(&cust).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			cust = model.SalesCustomer{
				ResellerID:     resellerID,
				TelegramUserID: tgUserID,
				Username:       strings.TrimSpace(username),
				ReferralCode:   generateReferralCode(resellerID, tgUserID),
			}
			if err := tx.Create(&cust).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if cust.TrialClaimed {
			return ErrTrialAlreadyClaimed
		}
		now := time.Now().UnixMilli()
		res := tx.Model(&model.SalesCustomer{}).
			Where("id = ? AND reseller_id = ? AND trial_claimed = ?", cust.Id, resellerID, false).
			Updates(map[string]any{"trial_claimed": true, "trial_claimed_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrTrialAlreadyClaimed
		}
		cust.TrialClaimed = true
		cust.TrialClaimedAt = now
		order = model.SalesOrder{ResellerID: resellerID, CustomerID: cust.Id, Type: OrderTypeTrial, Amount: 0, Status: OrderStatusApproved, Note: "free trial claimed"}
		return tx.Create(&order).Error
	})
	return &order, &cust, err
}
