package model

// ResellerBotConfig holds per-tenant Telegram and optional Bale sales bot settings.
// ResellerID 0 represents the primary panel administrator; >0 maps to a Reseller.Id.
// BotTokenEncrypted and BaleBotTokenEncrypted are never serialized into JSON responses.
type ResellerBotConfig struct {
	Id                    int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID            int    `json:"resellerId" gorm:"uniqueIndex;not null;default:0"`
	Enabled               bool   `json:"enabled" gorm:"default:false;not null"`
	BotTokenEncrypted     string `json:"-" gorm:"column:bot_token_encrypted;size:1024;default:''"`
	BotTokenSet           bool   `json:"botTokenSet" gorm:"-"`
	AdminChatID           int64  `json:"adminChatId" gorm:"column:admin_chat_id;default:0"`
	SupportUsername       string `json:"supportUsername" gorm:"column:support_username;size:64;default:''"`
	WelcomeMessage        string `json:"welcomeMessage" gorm:"column:welcome_message;size:1024;default:''"`
	CardPaymentInfo       string `json:"cardPaymentInfo" gorm:"column:card_payment_info;size:1024;default:''"`
	TargetInboundID       int    `json:"targetInboundId" gorm:"column:target_inbound_id;default:0"`
	FreeTrialEnabled      bool   `json:"freeTrialEnabled" gorm:"column:free_trial_enabled;default:false;not null"`
	TrialTrafficGB        int    `json:"trialTrafficGb" gorm:"column:trial_traffic_gb;default:1;not null"`
	TrialDurationHours    int    `json:"trialDurationHours" gorm:"column:trial_duration_hours;default:24;not null"`
	TrialDeviceLimit      int    `json:"trialDeviceLimit" gorm:"column:trial_device_limit;default:1;not null"`
	ReferralBonusAmount   int64  `json:"referralBonusAmount" gorm:"column:referral_bonus_amount;default:0;not null"`
	BaleEnabled           bool   `json:"baleEnabled" gorm:"column:bale_enabled;default:false;not null"`
	BaleBotTokenEncrypted string `json:"-" gorm:"column:bale_bot_token_encrypted;size:1024;default:''"`
	BaleBotTokenSet       bool   `json:"baleBotTokenSet" gorm:"-"`
	BaleAdminChatID       int64  `json:"baleAdminChatId" gorm:"column:bale_admin_chat_id;default:0"`
	PaymentEnabled        bool   `json:"paymentEnabled" gorm:"column:payment_enabled;default:false;not null"`
	PaymentProvider       string `json:"paymentProvider" gorm:"column:payment_provider;size:64;default:''"`
	CreatedAt             int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt             int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ResellerBotConfig) TableName() string { return "reseller_bot_configs" }

// SalesPlan defines a purchasable service plan owned by a single tenant.
type SalesPlan struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID   int    `json:"resellerId" gorm:"index;not null;default:0"`
	Name         string `json:"name" gorm:"size:128;not null"`
	Description  string `json:"description" gorm:"size:512;default:''"`
	Price        int64  `json:"price" gorm:"not null;default:0"`
	DurationDays int    `json:"durationDays" gorm:"column:duration_days;not null;default:30"`
	TrafficGB    int    `json:"trafficGb" gorm:"column:traffic_gb;not null;default:0"`
	DeviceLimit  int    `json:"deviceLimit" gorm:"column:device_limit;not null;default:0"`
	InboundID    int    `json:"inboundId" gorm:"column:inbound_id;not null;default:0"`
	Enabled      bool   `json:"enabled" gorm:"default:true;not null"`
	SortOrder    int    `json:"sortOrder" gorm:"column:sort_order;default:0;not null"`
	CreatedAt    int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt    int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesPlan) TableName() string { return "sales_plans" }

// SalesCustomer tracks a Telegram/Bale buyer scoped strictly to one reseller tenant.
type SalesCustomer struct {
	Id                   int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID           int    `json:"resellerId" gorm:"uniqueIndex:idx_sales_customer_tenant_tg;not null;default:0"`
	TelegramUserID       int64  `json:"telegramUserId" gorm:"column:telegram_user_id;uniqueIndex:idx_sales_customer_tenant_tg;not null"`
	Username             string `json:"username" gorm:"size:64;default:''"`
	WalletBalance        int64  `json:"walletBalance" gorm:"column:wallet_balance;not null;default:0"`
	TrialClaimed         bool   `json:"trialClaimed" gorm:"column:trial_claimed;default:false;not null"`
	TrialClaimedAt       int64  `json:"trialClaimedAt" gorm:"column:trial_claimed_at;default:0;not null"`
	ReferralCode         string `json:"referralCode" gorm:"column:referral_code;index;size:32;default:''"`
	ReferredByCustomerID int    `json:"referredByCustomerId" gorm:"column:referred_by_customer_id;index;default:0;not null"`
	ReferralRewarded     bool   `json:"referralRewarded" gorm:"column:referral_rewarded;default:false;not null"`
	CreatedAt            int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt            int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesCustomer) TableName() string { return "sales_customers" }

// SalesOrder records a tenant-scoped purchase, renewal, wallet top-up, or trial order.
type SalesOrder struct {
	Id             int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID     int    `json:"resellerId" gorm:"index;not null;default:0"`
	CustomerID     int    `json:"customerId" gorm:"column:customer_id;index;not null"`
	PlanID         int    `json:"planId" gorm:"column:plan_id;default:0;not null"`
	Type           string `json:"type" gorm:"size:32;not null"`
	Amount         int64  `json:"amount" gorm:"not null;default:0"`
	DiscountCode   string `json:"discountCode" gorm:"column:discount_code;size:64;default:''"`
	DiscountAmount int64  `json:"discountAmount" gorm:"column:discount_amount;default:0;not null"`
	Status         string `json:"status" gorm:"size:32;index;not null"`
	ReceiptRef     string `json:"receiptRef" gorm:"column:receipt_ref;size:255;default:''"`
	ClientEmail    string `json:"clientEmail" gorm:"column:client_email;size:191;default:''"`
	Note           string `json:"note" gorm:"size:512;default:''"`
	CreatedAt      int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesOrder) TableName() string { return "sales_orders" }

// SalesWalletTx is an append-only ledger entry for every customer wallet mutation.
type SalesWalletTx struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID   int    `json:"resellerId" gorm:"index;not null;default:0"`
	CustomerID   int    `json:"customerId" gorm:"column:customer_id;index;not null"`
	Delta        int64  `json:"delta" gorm:"not null"`
	BalanceAfter int64  `json:"balanceAfter" gorm:"column:balance_after;not null"`
	Reason       string `json:"reason" gorm:"size:255;default:''"`
	OrderID      int    `json:"orderId" gorm:"column:order_id;default:0;not null"`
	CreatedAt    int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (SalesWalletTx) TableName() string { return "sales_wallet_txs" }

// SalesDiscountCode defines a reseller-scoped promotional discount code.
type SalesDiscountCode struct {
	Id             int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID     int    `json:"resellerId" gorm:"uniqueIndex:idx_sales_discount_tenant_code;not null;default:0"`
	Code           string `json:"code" gorm:"uniqueIndex:idx_sales_discount_tenant_code;size:64;not null"`
	DiscountType   string `json:"discountType" gorm:"column:discount_type;size:16;not null;default:'percent'"`
	Value          int64  `json:"value" gorm:"not null;default:0"`
	MinOrderAmount int64  `json:"minOrderAmount" gorm:"column:min_order_amount;not null;default:0"`
	MaxUses        int    `json:"maxUses" gorm:"column:max_uses;not null;default:0"`
	UsedCount      int    `json:"usedCount" gorm:"column:used_count;not null;default:0"`
	ExpiresAt      int64  `json:"expiresAt" gorm:"column:expires_at;not null;default:0"`
	Enabled        bool   `json:"enabled" gorm:"default:true;not null"`
	CreatedAt      int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesDiscountCode) TableName() string { return "sales_discount_codes" }

// SalesBroadcast records a reseller-scoped scheduled or immediate broadcast message.
type SalesBroadcast struct {
	Id              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID      int    `json:"resellerId" gorm:"index;not null;default:0"`
	Message         string `json:"message" gorm:"size:4096;not null"`
	Status          string `json:"status" gorm:"size:24;index;not null;default:'draft'"`
	ScheduledAt     int64  `json:"scheduledAt" gorm:"column:scheduled_at;not null;default:0"`
	SentCount       int    `json:"sentCount" gorm:"column:sent_count;not null;default:0"`
	FailedCount     int    `json:"failedCount" gorm:"column:failed_count;not null;default:0"`
	TotalTargets    int    `json:"totalTargets" gorm:"column:total_targets;not null;default:0"`
	CancelRequested bool   `json:"cancelRequested" gorm:"column:cancel_requested;default:false;not null"`
	CreatedAt       int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt       int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesBroadcast) TableName() string { return "sales_broadcasts" }

// PaymentWebhookEvent deduplicates payment provider webhooks to prevent double fulfillment.
type PaymentWebhookEvent struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID int    `json:"resellerId" gorm:"index;not null;default:0"`
	Provider   string `json:"provider" gorm:"uniqueIndex:idx_payment_webhook_provider_event;size:64;not null"`
	EventID    string `json:"eventId" gorm:"column:event_id;uniqueIndex:idx_payment_webhook_provider_event;size:128;not null"`
	OrderID    int    `json:"orderId" gorm:"column:order_id;index;default:0;not null"`
	Status     string `json:"status" gorm:"size:32;default:'processed';not null"`
	CreatedAt  int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (PaymentWebhookEvent) TableName() string { return "payment_webhook_events" }
