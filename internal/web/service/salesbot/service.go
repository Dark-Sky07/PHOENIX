package salesbot

import (
	"errors"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

const (
	OrderTypePurchase    = "purchase"
	OrderTypeRenewal     = "renewal"
	OrderTypeWalletTopup = "wallet_topup"
	OrderTypeTrial       = "trial"

	OrderStatusPendingPayment = "pending_payment"
	OrderStatusPendingReview  = "pending_review"
	OrderStatusApproved       = "approved"
	OrderStatusRejected       = "rejected"
	OrderStatusFulfilled      = "fulfilled"
	OrderStatusFailed         = "failed"
)

var (
	ErrNotFound            = errors.New("salesbot record not found")
	ErrInvalidTransition   = errors.New("invalid order state transition")
	ErrInsufficientBalance = errors.New("insufficient wallet balance")
	ErrTrialDisabled       = errors.New("free trial is disabled")
	ErrTrialAlreadyClaimed = errors.New("free trial already claimed")
	ErrInvalidAmount       = errors.New("invalid amount or quota value")
	ErrInvalidOrderType    = errors.New("invalid order type")
	ErrDiscountInvalid     = errors.New("discount code is invalid or inactive")
	ErrDiscountExpired     = errors.New("discount code has expired")
	ErrDiscountMaxUses     = errors.New("discount code usage limit reached")
	ErrDiscountMinOrder    = errors.New("order amount is below discount minimum")
	ErrSelfReferral        = errors.New("self-referral is not allowed")
	ErrReferralAlreadySet  = errors.New("customer already has a referrer")
	ErrBroadcastEmpty      = errors.New("broadcast message cannot be empty")
	ErrBroadcastState      = errors.New("invalid broadcast state transition")
	ErrPaymentDisabled     = errors.New("payment gateway is disabled")
	ErrInvalidSignature    = errors.New("invalid payment webhook signature")
	ErrDuplicateWebhook    = errors.New("payment webhook event already processed")
)

// SalesStats summarizes tenant-scoped sales metrics.
type SalesStats struct {
	TotalOrders     int64 `json:"totalOrders"`
	ApprovedOrders  int64 `json:"approvedOrders"`
	ApprovedRevenue int64 `json:"approvedRevenue"`
	ActiveCustomers int64 `json:"activeCustomers"`
	TrialCount      int64 `json:"trialCount"`
}

// SaveConfigInput holds writable tenant bot configuration fields.
type SaveConfigInput struct {
	Enabled             bool   `json:"enabled"`
	BotToken            string `json:"botToken"`
	AdminChatID         int64  `json:"adminChatId"`
	SupportUsername     string `json:"supportUsername"`
	WelcomeMessage      string `json:"welcomeMessage"`
	CardPaymentInfo     string `json:"cardPaymentInfo"`
	TargetInboundID     int    `json:"targetInboundId"`
	FreeTrialEnabled    bool   `json:"freeTrialEnabled"`
	TrialTrafficGB      int    `json:"trialTrafficGb"`
	TrialDurationHours  int    `json:"trialDurationHours"`
	TrialDeviceLimit    int    `json:"trialDeviceLimit"`
	ReferralBonusAmount int64  `json:"referralBonusAmount"`
	BaleEnabled         bool   `json:"baleEnabled"`
	BaleBotToken        string `json:"baleBotToken"`
	BaleAdminChatID     int64  `json:"baleAdminChatId"`
	PaymentEnabled      bool   `json:"paymentEnabled"`
	PaymentProvider     string `json:"paymentProvider"`
}

// SalesBotService provides strictly tenant-isolated sales bot operations.
type SalesBotService struct {
	KeyOverride string
}

func (s *SalesBotService) GetConfig(resellerID int) (*model.ResellerBotConfig, error) {
	var cfg model.ResellerBotConfig
	err := database.GetDB().Where("reseller_id = ?", resellerID).First(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &model.ResellerBotConfig{
			ResellerID:         resellerID,
			TrialTrafficGB:     1,
			TrialDurationHours: 24,
			TrialDeviceLimit:   1,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.BotTokenSet = cfg.BotTokenEncrypted != ""
	cfg.BaleBotTokenSet = cfg.BaleBotTokenEncrypted != ""
	return &cfg, nil
}

func (s *SalesBotService) SaveConfig(resellerID int, in SaveConfigInput) (*model.ResellerBotConfig, error) {
	if in.ReferralBonusAmount < 0 {
		return nil, ErrInvalidAmount
	}
	db := database.GetDB()
	var cfg model.ResellerBotConfig
	err := db.Where("reseller_id = ?", resellerID).First(&cfg).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	isNew := errors.Is(err, gorm.ErrRecordNotFound)
	cfg.ResellerID = resellerID
	cfg.Enabled = in.Enabled
	cfg.AdminChatID = in.AdminChatID
	cfg.SupportUsername = strings.TrimSpace(in.SupportUsername)
	cfg.WelcomeMessage = strings.TrimSpace(in.WelcomeMessage)
	cfg.CardPaymentInfo = strings.TrimSpace(in.CardPaymentInfo)
	cfg.TargetInboundID = in.TargetInboundID
	cfg.FreeTrialEnabled = in.FreeTrialEnabled
	cfg.ReferralBonusAmount = in.ReferralBonusAmount
	cfg.BaleEnabled = in.BaleEnabled
	cfg.BaleAdminChatID = in.BaleAdminChatID
	cfg.PaymentEnabled = in.PaymentEnabled
	cfg.PaymentProvider = strings.TrimSpace(in.PaymentProvider)
	if in.TrialTrafficGB > 0 {
		cfg.TrialTrafficGB = in.TrialTrafficGB
	} else if cfg.TrialTrafficGB <= 0 {
		cfg.TrialTrafficGB = 1
	}
	if in.TrialDurationHours > 0 {
		cfg.TrialDurationHours = in.TrialDurationHours
	} else if cfg.TrialDurationHours <= 0 {
		cfg.TrialDurationHours = 24
	}
	if in.TrialDeviceLimit > 0 {
		cfg.TrialDeviceLimit = in.TrialDeviceLimit
	} else if cfg.TrialDeviceLimit <= 0 {
		cfg.TrialDeviceLimit = 1
	}
	if tok := strings.TrimSpace(in.BotToken); tok != "" {
		enc, err := EncryptBotToken(tok, s.KeyOverride)
		if err != nil {
			return nil, err
		}
		cfg.BotTokenEncrypted = enc
	}
	if baleTok := strings.TrimSpace(in.BaleBotToken); baleTok != "" {
		enc, err := EncryptBotToken(baleTok, s.KeyOverride)
		if err != nil {
			return nil, err
		}
		cfg.BaleBotTokenEncrypted = enc
	}
	if isNew {
		err = db.Create(&cfg).Error
	} else {
		err = db.Save(&cfg).Error
	}
	if err != nil {
		return nil, err
	}
	cfg.BotTokenSet = cfg.BotTokenEncrypted != ""
	cfg.BaleBotTokenSet = cfg.BaleBotTokenEncrypted != ""
	return &cfg, nil
}

func (s *SalesBotService) ListPlans(resellerID int, enabledOnly bool) ([]model.SalesPlan, error) {
	q := database.GetDB().Where("reseller_id = ?", resellerID)
	if enabledOnly {
		q = q.Where("enabled = ?", true)
	}
	var plans []model.SalesPlan
	return plans, q.Order("sort_order ASC, id ASC").Find(&plans).Error
}

func (s *SalesBotService) CreatePlan(resellerID int, p model.SalesPlan) (*model.SalesPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || p.Price < 0 || p.DurationDays < 0 || p.TrafficGB < 0 || p.DeviceLimit < 0 {
		return nil, ErrInvalidAmount
	}
	p.Id = 0
	p.ResellerID = resellerID
	if p.DurationDays == 0 {
		p.DurationDays = 30
	}
	return &p, database.GetDB().Create(&p).Error
}

func (s *SalesBotService) UpdatePlan(resellerID int, planID int, p model.SalesPlan) (*model.SalesPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || p.Price < 0 || p.DurationDays < 0 || p.TrafficGB < 0 || p.DeviceLimit < 0 {
		return nil, ErrInvalidAmount
	}
	db := database.GetDB()
	var existing model.SalesPlan
	if err := db.Where("id = ? AND reseller_id = ?", planID, resellerID).First(&existing).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	existing.Name = p.Name
	existing.Description = strings.TrimSpace(p.Description)
	existing.Price = p.Price
	existing.DurationDays = p.DurationDays
	existing.TrafficGB = p.TrafficGB
	existing.DeviceLimit = p.DeviceLimit
	existing.InboundID = p.InboundID
	existing.Enabled = p.Enabled
	existing.SortOrder = p.SortOrder
	return &existing, db.Save(&existing).Error
}

func (s *SalesBotService) DeletePlan(resellerID int, planID int) error {
	res := database.GetDB().Where("id = ? AND reseller_id = ?", planID, resellerID).Delete(&model.SalesPlan{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SalesBotService) GetOrCreateCustomer(resellerID int, tgUserID int64, username string) (*model.SalesCustomer, error) {
	db := database.GetDB()
	var cust model.SalesCustomer
	err := db.Where("reseller_id = ? AND telegram_user_id = ?", resellerID, tgUserID).First(&cust).Error
	if err == nil {
		if u := strings.TrimSpace(username); u != "" && cust.Username != u {
			_ = db.Model(&cust).Update("username", u).Error
			cust.Username = u
		}
		if cust.ReferralCode == "" {
			if code, err := s.EnsureReferralCode(resellerID, cust.Id); err == nil {
				cust.ReferralCode = code
			}
		}
		return &cust, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	cust = model.SalesCustomer{
		ResellerID:     resellerID,
		TelegramUserID: tgUserID,
		Username:       strings.TrimSpace(username),
		ReferralCode:   generateReferralCode(resellerID, tgUserID),
	}
	return &cust, db.Create(&cust).Error
}

func (s *SalesBotService) ListCustomers(resellerID int) ([]model.SalesCustomer, error) {
	var customers []model.SalesCustomer
	return customers, database.GetDB().Where("reseller_id = ?", resellerID).Order("id DESC").Find(&customers).Error
}

func adjustWalletTx(tx *gorm.DB, resellerID int, customerID int, delta int64, reason string, orderID int) (*model.SalesCustomer, *model.SalesWalletTx, error) {
	var cust model.SalesCustomer
	if err := tx.Where("id = ? AND reseller_id = ?", customerID, resellerID).First(&cust).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	next := cust.WalletBalance + delta
	if next < 0 {
		return nil, nil, ErrInsufficientBalance
	}
	if err := tx.Model(&model.SalesCustomer{}).Where("id = ? AND reseller_id = ?", customerID, resellerID).Update("wallet_balance", next).Error; err != nil {
		return nil, nil, err
	}
	cust.WalletBalance = next
	entry := &model.SalesWalletTx{ResellerID: resellerID, CustomerID: customerID, Delta: delta, BalanceAfter: next, Reason: strings.TrimSpace(reason), OrderID: orderID}
	return &cust, entry, tx.Create(entry).Error
}

func (s *SalesBotService) AdjustWallet(resellerID int, customerID int, delta int64, reason string, orderID int) (*model.SalesCustomer, *model.SalesWalletTx, error) {
	var cust *model.SalesCustomer
	var entry *model.SalesWalletTx
	err := database.GetDB().Transaction(func(tx *gorm.DB) error {
		var txErr error
		cust, entry, txErr = adjustWalletTx(tx, resellerID, customerID, delta, reason, orderID)
		return txErr
	})
	return cust, entry, err
}

func (s *SalesBotService) GetStats(resellerID int) (*SalesStats, error) {
	db := database.GetDB()
	stats := &SalesStats{}
	if err := db.Model(&model.SalesOrder{}).Where("reseller_id = ?", resellerID).Count(&stats.TotalOrders).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.SalesOrder{}).Where("reseller_id = ? AND status IN ?", resellerID, []string{OrderStatusApproved, OrderStatusFulfilled}).Count(&stats.ApprovedOrders).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.SalesOrder{}).Where("reseller_id = ? AND type = ?", resellerID, OrderTypeTrial).Count(&stats.TrialCount).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.SalesCustomer{}).Where("reseller_id = ?", resellerID).Count(&stats.ActiveCustomers).Error; err != nil {
		return nil, err
	}
	var rev struct{ Total int64 }
	if err := db.Model(&model.SalesOrder{}).Select("COALESCE(SUM(amount), 0) AS total").Where("reseller_id = ? AND type <> ? AND status IN ?", resellerID, OrderTypeTrial, []string{OrderStatusApproved, OrderStatusFulfilled}).Scan(&rev).Error; err != nil {
		return nil, err
	}
	stats.ApprovedRevenue = rev.Total
	return stats, nil
}
