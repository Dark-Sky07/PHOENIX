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
	OrderTypeExtraTopup  = "extra_topup"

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
	ErrChannelJoinRequired = errors.New("channel membership required")
	ErrTicketEmpty         = errors.New("support ticket message cannot be empty")
	ErrSupportDisabled     = errors.New("support tickets are disabled")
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
	Enabled                bool   `json:"enabled"`
	BotLanguage            string `json:"botLanguage"`
	BotToken               string `json:"botToken"`
	AdminChatID            int64  `json:"adminChatId"`
	SupportUsername        string `json:"supportUsername"`
	WelcomeMessage         string `json:"welcomeMessage"`
	RulesMessage           string `json:"rulesMessage"`
	FooterMessage          string `json:"footerMessage"`
	CardPaymentInfo        string `json:"cardPaymentInfo"`
	CardNumber             string `json:"cardNumber"`
	CardHolderName         string `json:"cardHolderName"`
	CardPaymentNote        string `json:"cardPaymentNote"`
	TargetInboundID        int    `json:"targetInboundId"`
	FreeTrialEnabled       bool   `json:"freeTrialEnabled"`
	TrialTrafficGB         int    `json:"trialTrafficGb"`
	TrialDurationHours     int    `json:"trialDurationHours"`
	TrialDeviceLimit       int    `json:"trialDeviceLimit"`
	ReferralBonusAmount    int64  `json:"referralBonusAmount"`
	ExpiryWarnHours        int    `json:"expiryWarnHours"`
	TrafficWarnPct         int    `json:"trafficWarnPct"`
	AutoRenewEnabled       bool   `json:"autoRenewEnabled"`
	ExtraTrafficPricePerGB int64  `json:"extraTrafficPricePerGb"`
	ExtraDayPrice          int64  `json:"extraDayPrice"`
	ForceJoinEnabled       bool   `json:"forceJoinEnabled"`
	ForceJoinChannel       string `json:"forceJoinChannel"`
	SupportEnabled         bool   `json:"supportEnabled"`
	BaleEnabled            bool   `json:"baleEnabled"`
	BaleBotToken           string `json:"baleBotToken"`
	BaleAdminChatID        int64  `json:"baleAdminChatId"`
	PaymentEnabled         bool   `json:"paymentEnabled"`
	PaymentProvider        string `json:"paymentProvider"`
	ZarinpalEnabled        bool   `json:"zarinpalEnabled"`
	ZarinpalMerchantID     string `json:"zarinpalMerchantId"`
	ZarinpalSandbox        bool   `json:"zarinpalSandbox"`
	StarsEnabled           bool   `json:"starsEnabled"`
	CryptoEnabled          bool   `json:"cryptoEnabled"`
	CryptoAPIKey           string `json:"cryptoApiKey"`
	CryptoIPNSecret        string `json:"cryptoIpnSecret"`
}

// SalesBotService provides strictly tenant-isolated sales bot operations.
type SalesBotService struct {
	KeyOverride string
}

// NormalizeBotLanguage returns "en" for English, "ckb" for Sorani Kurdish, and "fa" otherwise (default).
func NormalizeBotLanguage(lang string) string {
	norm := strings.ToLower(strings.TrimSpace(lang))
	switch {
	case strings.HasPrefix(norm, "en"):
		return "en"
	case strings.HasPrefix(norm, "ckb") || strings.HasPrefix(norm, "ku"):
		return "ckb"
	default:
		return "fa"
	}
}

func hydrateConfigFlags(cfg *model.ResellerBotConfig) {
	if cfg == nil {
		return
	}
	cfg.BotTokenSet = cfg.BotTokenEncrypted != ""
	cfg.BaleBotTokenSet = cfg.BaleBotTokenEncrypted != ""
	cfg.ZarinpalMerchantIDSet = cfg.ZarinpalMerchantIDEnc != ""
	cfg.CryptoAPIKeySet = cfg.CryptoAPIKeyEnc != ""
	cfg.CryptoIPNSecretSet = cfg.CryptoIPNSecretEnc != ""
	cfg.BotLanguage = NormalizeBotLanguage(cfg.BotLanguage)
}

func (s *SalesBotService) GetConfig(resellerID int) (*model.ResellerBotConfig, error) {
	var cfg model.ResellerBotConfig
	err := database.GetDB().Where("reseller_id = ?", resellerID).First(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &model.ResellerBotConfig{
			ResellerID:         resellerID,
			BotLanguage:        "fa",
			TrialTrafficGB:     1,
			TrialDurationHours: 24,
			TrialDeviceLimit:   1,
			ExpiryWarnHours:    48,
			TrafficWarnPct:     80,
			SupportEnabled:     true,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	hydrateConfigFlags(&cfg)
	return &cfg, nil
}

func (s *SalesBotService) SaveConfig(resellerID int, in SaveConfigInput) (*model.ResellerBotConfig, error) {
	if in.ReferralBonusAmount < 0 || in.ExtraTrafficPricePerGB < 0 || in.ExtraDayPrice < 0 {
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
	if strings.TrimSpace(in.BotLanguage) != "" {
		cfg.BotLanguage = NormalizeBotLanguage(in.BotLanguage)
	} else if cfg.BotLanguage == "" {
		cfg.BotLanguage = "fa"
	}
	cfg.AdminChatID = in.AdminChatID
	cfg.SupportUsername = strings.TrimSpace(in.SupportUsername)
	cfg.WelcomeMessage = strings.TrimSpace(in.WelcomeMessage)
	cfg.RulesMessage = strings.TrimSpace(in.RulesMessage)
	cfg.FooterMessage = strings.TrimSpace(in.FooterMessage)
	cfg.CardPaymentInfo = strings.TrimSpace(in.CardPaymentInfo)
	cfg.CardNumber = strings.TrimSpace(in.CardNumber)
	cfg.CardHolderName = strings.TrimSpace(in.CardHolderName)
	cfg.CardPaymentNote = strings.TrimSpace(in.CardPaymentNote)
	cfg.TargetInboundID = in.TargetInboundID
	cfg.FreeTrialEnabled = in.FreeTrialEnabled
	cfg.ReferralBonusAmount = in.ReferralBonusAmount
	cfg.AutoRenewEnabled = in.AutoRenewEnabled
	cfg.ExtraTrafficPricePerGB = in.ExtraTrafficPricePerGB
	cfg.ExtraDayPrice = in.ExtraDayPrice
	cfg.ForceJoinEnabled = in.ForceJoinEnabled
	cfg.ForceJoinChannel = strings.TrimSpace(in.ForceJoinChannel)
	cfg.SupportEnabled = in.SupportEnabled
	cfg.BaleEnabled = in.BaleEnabled
	cfg.BaleAdminChatID = in.BaleAdminChatID
	cfg.PaymentEnabled = in.PaymentEnabled
	cfg.PaymentProvider = strings.TrimSpace(in.PaymentProvider)
	cfg.ZarinpalEnabled = in.ZarinpalEnabled
	cfg.ZarinpalSandbox = in.ZarinpalSandbox
	cfg.StarsEnabled = in.StarsEnabled
	cfg.CryptoEnabled = in.CryptoEnabled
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
	if in.ExpiryWarnHours > 0 {
		cfg.ExpiryWarnHours = in.ExpiryWarnHours
	} else if cfg.ExpiryWarnHours <= 0 {
		cfg.ExpiryWarnHours = 48
	}
	if in.TrafficWarnPct > 0 && in.TrafficWarnPct <= 100 {
		cfg.TrafficWarnPct = in.TrafficWarnPct
	} else if cfg.TrafficWarnPct <= 0 {
		cfg.TrafficWarnPct = 80
	}
	if err := s.encryptIfSet(in.BotToken, &cfg.BotTokenEncrypted); err != nil {
		return nil, err
	}
	if err := s.encryptIfSet(in.BaleBotToken, &cfg.BaleBotTokenEncrypted); err != nil {
		return nil, err
	}
	if err := s.encryptIfSet(in.ZarinpalMerchantID, &cfg.ZarinpalMerchantIDEnc); err != nil {
		return nil, err
	}
	if err := s.encryptIfSet(in.CryptoAPIKey, &cfg.CryptoAPIKeyEnc); err != nil {
		return nil, err
	}
	if err := s.encryptIfSet(in.CryptoIPNSecret, &cfg.CryptoIPNSecretEnc); err != nil {
		return nil, err
	}
	if isNew {
		err = db.Create(&cfg).Error
	} else {
		err = db.Save(&cfg).Error
	}
	if err != nil {
		return nil, err
	}
	hydrateConfigFlags(&cfg)
	return &cfg, nil
}

func (s *SalesBotService) encryptIfSet(raw string, dst *string) error {
	tok := strings.TrimSpace(raw)
	if tok == "" {
		return nil
	}
	enc, err := EncryptBotToken(tok, s.KeyOverride)
	if err != nil {
		return err
	}
	*dst = enc
	return nil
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
