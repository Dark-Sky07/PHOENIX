package model

// ResellerBotConfig holds per-tenant Telegram sales bot settings.
// ResellerID 0 represents the primary panel administrator; >0 maps to a Reseller.Id.
// BotTokenEncrypted is never serialized into JSON responses.
type ResellerBotConfig struct {
	Id                 int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID         int    `json:"resellerId" gorm:"uniqueIndex;not null;default:0"`
	Enabled            bool   `json:"enabled" gorm:"default:false;not null"`
	BotTokenEncrypted  string `json:"-" gorm:"column:bot_token_encrypted;size:1024;default:''"`
	BotTokenSet        bool   `json:"botTokenSet" gorm:"-"`
	AdminChatID        int64  `json:"adminChatId" gorm:"column:admin_chat_id;default:0"`
	SupportUsername    string `json:"supportUsername" gorm:"column:support_username;size:64;default:''"`
	WelcomeMessage     string `json:"welcomeMessage" gorm:"column:welcome_message;size:1024;default:''"`
	CardPaymentInfo    string `json:"cardPaymentInfo" gorm:"column:card_payment_info;size:1024;default:''"`
	TargetInboundID    int    `json:"targetInboundId" gorm:"column:target_inbound_id;default:0"`
	FreeTrialEnabled   bool   `json:"freeTrialEnabled" gorm:"column:free_trial_enabled;default:false;not null"`
	TrialTrafficGB     int    `json:"trialTrafficGb" gorm:"column:trial_traffic_gb;default:1;not null"`
	TrialDurationHours int    `json:"trialDurationHours" gorm:"column:trial_duration_hours;default:24;not null"`
	TrialDeviceLimit   int    `json:"trialDeviceLimit" gorm:"column:trial_device_limit;default:1;not null"`
	CreatedAt          int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt          int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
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

// SalesCustomer tracks a Telegram buyer scoped strictly to one reseller tenant.
type SalesCustomer struct {
	Id             int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID     int    `json:"resellerId" gorm:"uniqueIndex:idx_sales_customer_tenant_tg;not null;default:0"`
	TelegramUserID int64  `json:"telegramUserId" gorm:"column:telegram_user_id;uniqueIndex:idx_sales_customer_tenant_tg;not null"`
	Username       string `json:"username" gorm:"size:64;default:''"`
	WalletBalance  int64  `json:"walletBalance" gorm:"column:wallet_balance;not null;default:0"`
	TrialClaimed   bool   `json:"trialClaimed" gorm:"column:trial_claimed;default:false;not null"`
	TrialClaimedAt int64  `json:"trialClaimedAt" gorm:"column:trial_claimed_at;default:0;not null"`
	CreatedAt      int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (SalesCustomer) TableName() string { return "sales_customers" }

// SalesOrder records a tenant-scoped purchase, renewal, wallet top-up, or trial order.
type SalesOrder struct {
	Id          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerID  int    `json:"resellerId" gorm:"index;not null;default:0"`
	CustomerID  int    `json:"customerId" gorm:"column:customer_id;index;not null"`
	PlanID      int    `json:"planId" gorm:"column:plan_id;default:0;not null"`
	Type        string `json:"type" gorm:"size:32;not null"`
	Amount      int64  `json:"amount" gorm:"not null;default:0"`
	Status      string `json:"status" gorm:"size:32;index;not null"`
	ReceiptRef  string `json:"receiptRef" gorm:"column:receipt_ref;size:255;default:''"`
	ClientEmail string `json:"clientEmail" gorm:"column:client_email;size:191;default:''"`
	Note        string `json:"note" gorm:"size:512;default:''"`
	CreatedAt   int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt   int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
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
