package model

// CustomerAccount is a portal-only principal. It must never be used as a
// panel/reseller user or be accepted by the administrator API middleware.
type CustomerAccount struct {
	ID              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Email           string `json:"email" gorm:"size:254;uniqueIndex;not null"`
	PasswordHash    string `json:"-" gorm:"size:255;not null"`
	State           string `json:"state" gorm:"size:16;not null;default:active;index"`
	EmailVerifiedAt int64  `json:"emailVerifiedAt" gorm:"not null;default:0"`
	LoginEpoch      int64  `json:"-" gorm:"not null;default:0"`
	CreatedAt       int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt       int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (CustomerAccount) TableName() string { return "customer_accounts" }

// CustomerSession stores a digest of an opaque portal token, not the token.
type CustomerSession struct {
	ID          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	AccountID   int    `json:"accountId" gorm:"column:account_id;index;not null"`
	SessionHash string `json:"-" gorm:"size:64;uniqueIndex;not null"`
	CSRFHash    string `json:"-" gorm:"size:64;not null"`
	LoginEpoch  int64  `json:"-" gorm:"not null;default:0"`
	IP          string `json:"ip" gorm:"size:64"`
	UserAgent   string `json:"userAgent" gorm:"size:256"`
	CreatedAt   int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	LastSeenAt  int64  `json:"lastSeenAt" gorm:"not null;default:0;index"`
	ExpiresAt   int64  `json:"expiresAt" gorm:"not null;default:0;index"`
}

func (CustomerSession) TableName() string { return "customer_sessions" }

// ShopProduct is an administrator-curated immutable-priced commercial offer.
// TemplateID references a reviewed UserTemplate at order creation time; orders
// store their own snapshot so later edits cannot alter a sale.
type ShopProduct struct {
	ID          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Slug        string `json:"slug" gorm:"size:64;uniqueIndex;not null"`
	Name        string `json:"name" gorm:"size:128;not null"`
	Description string `json:"description" gorm:"size:1024"`
	TemplateID  int    `json:"templateId" gorm:"column:template_id;index;not null"`
	Currency    string `json:"currency" gorm:"size:8;not null"`
	AmountMinor int64  `json:"amountMinor" gorm:"column:amount_minor;not null"`
	Active      bool   `json:"active" gorm:"not null;default:false;index"`
	SortOrder   int    `json:"sortOrder" gorm:"column:sort_order;not null;default:0"`
	CreatedAt   int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt   int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopProduct) TableName() string { return "shop_products" }

// ShopOrder is the durable customer order. ProductSnapshot is a bounded JSON
// representation of the chosen product and template at purchase time.
type ShopOrder struct {
	ID                    int    `json:"id" gorm:"primaryKey;autoIncrement"`
	PublicID              string `json:"publicId" gorm:"column:public_id;size:64;uniqueIndex;not null"`
	CustomerAccountID     int    `json:"customerAccountId" gorm:"column:customer_account_id;index;not null"`
	ProductID             int    `json:"productId" gorm:"column:product_id;index;not null"`
	ProductSnapshot       string `json:"-" gorm:"column:product_snapshot;type:text;not null"`
	PaymentOrderID        string `json:"paymentOrderId" gorm:"column:payment_order_id;size:64;uniqueIndex;not null"`
	AmountMinor           int64  `json:"amountMinor" gorm:"column:amount_minor;not null"`
	Currency              string `json:"currency" gorm:"size:8;not null"`
	Status                string `json:"status" gorm:"size:32;not null;default:pending_payment;index"`
	FulfillmentError      string `json:"fulfillmentError,omitempty" gorm:"column:fulfillment_error;size:512"`
	FulfillmentAttempts   int    `json:"fulfillmentAttempts" gorm:"column:fulfillment_attempts;not null;default:0"`
	FulfillmentLeaseUntil int64  `json:"fulfillmentLeaseUntil" gorm:"column:fulfillment_lease_until;not null;default:0;index"`
	CreatedAt             int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt             int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
	PaidAt                int64  `json:"paidAt" gorm:"column:paid_at;not null;default:0"`
	FulfilledAt           int64  `json:"fulfilledAt" gorm:"column:fulfilled_at;not null;default:0"`
}

func (ShopOrder) TableName() string { return "shop_orders" }

// CustomerService binds a portal account to exactly one client identity.
type CustomerService struct {
	ID                int    `json:"id" gorm:"primaryKey;autoIncrement"`
	CustomerAccountID int    `json:"customerAccountId" gorm:"column:customer_account_id;index;not null"`
	ClientEmail       string `json:"clientEmail" gorm:"column:client_email;size:254;uniqueIndex;not null"`
	ClientSubID       string `json:"-" gorm:"column:client_sub_id;size:64;index;not null;default:''"`
	ShopOrderID       int    `json:"shopOrderId" gorm:"column:shop_order_id;uniqueIndex;not null"`
	Status            string `json:"status" gorm:"size:32;not null;default:provisioning;index"`
	CreatedAt         int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt         int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (CustomerService) TableName() string { return "customer_services" }

// NotificationEndpoint is an opt-in customer delivery destination. Address is
// encrypted; AddressHash permits deduplication without exposing its value.
type NotificationEndpoint struct {
	ID                    int    `json:"id" gorm:"primaryKey;autoIncrement"`
	CustomerAccountID     int    `json:"customerAccountId" gorm:"column:customer_account_id;index;not null"`
	Channel               string `json:"channel" gorm:"size:16;not null;index"`
	AddressEncrypted      string `json:"-" gorm:"column:address_encrypted;type:text;not null"`
	AddressHash           string `json:"-" gorm:"column:address_hash;size:64;not null;uniqueIndex:idx_notification_endpoint_address"`
	VerificationHash      string `json:"-" gorm:"column:verification_hash;size:64;not null;default:''"`
	VerificationExpiresAt int64  `json:"-" gorm:"column:verification_expires_at;not null;default:0;index"`
	VerificationAttempts  int    `json:"-" gorm:"column:verification_attempts;not null;default:0"`
	Enabled               bool   `json:"enabled" gorm:"not null;default:false;index"`
	VerifiedAt            int64  `json:"verifiedAt" gorm:"column:verified_at;not null;default:0"`
	CreatedAt             int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt             int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (NotificationEndpoint) TableName() string { return "notification_endpoints" }

// NotificationProvider stores one administrator-approved channel configuration.
// ConfigEncrypted holds credentials encrypted with the panel secret; no provider
// accepts an arbitrary transport URL or executable integration payload.
type NotificationProvider struct {
	ID              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Channel         string `json:"channel" gorm:"size:16;uniqueIndex;not null"`
	ConfigEncrypted string `json:"-" gorm:"column:config_encrypted;type:text;not null"`
	Enabled         bool   `json:"enabled" gorm:"not null;default:false;index"`
	CreatedAt       int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt       int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (NotificationProvider) TableName() string { return "notification_providers" }

// NotificationDelivery is a bounded durable, at-least-once delivery outbox.
// Body is encrypted at rest; callers must not put client configuration links
// or other long-lived credentials in notification content.
type NotificationDelivery struct {
	ID            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	EndpointID    int    `json:"endpointId" gorm:"column:endpoint_id;index;not null"`
	Event         string `json:"event" gorm:"size:96;index;not null"`
	Subject       string `json:"subject" gorm:"size:256"`
	Body          string `json:"-" gorm:"type:text;not null"`
	Status        string `json:"status" gorm:"size:16;index;not null;default:pending"`
	Attempts      int    `json:"attempts" gorm:"not null;default:0"`
	NextAttemptAt int64  `json:"nextAttemptAt" gorm:"column:next_attempt_at;index;not null;default:0"`
	LastError     string `json:"lastError,omitempty" gorm:"column:last_error;size:512"`
	CreatedAt     int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	DeliveredAt   int64  `json:"deliveredAt" gorm:"column:delivered_at;not null;default:0"`
}

func (NotificationDelivery) TableName() string { return "notification_deliveries" }

// AddonPublisher is a curated trust anchor. PublicKey is an Ed25519 key encoded
// as base64; private material is never uploaded or stored by the panel.
type AddonPublisher struct {
	ID        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	KeyID     string `json:"keyId" gorm:"column:key_id;size:64;uniqueIndex;not null"`
	Name      string `json:"name" gorm:"size:128;not null"`
	PublicKey string `json:"publicKey" gorm:"column:public_key;size:128;not null"`
	Enabled   bool   `json:"enabled" gorm:"not null;default:false;index"`
	CreatedAt int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (AddonPublisher) TableName() string { return "addon_publishers" }

// AddonRelease is a signed declarative manifest. It deliberately stores no
// executable artifact location or instructions.
type AddonRelease struct {
	ID          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	PublisherID int    `json:"publisherId" gorm:"column:publisher_id;index;not null"`
	AddonKey    string `json:"addonKey" gorm:"column:addon_key;size:64;uniqueIndex:idx_addon_release_version,priority:1;not null"`
	Version     string `json:"version" gorm:"size:64;uniqueIndex:idx_addon_release_version,priority:2;not null"`
	Manifest    string `json:"-" gorm:"type:text;not null"`
	Digest      string `json:"digest" gorm:"size:64;not null"`
	Signature   string `json:"signature" gorm:"type:text;not null"`
	State       string `json:"state" gorm:"size:16;not null;default:published;index"`
	CreatedAt   int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (AddonRelease) TableName() string { return "addon_releases" }

// AddonInstallation records an explicit panel approval. It does not execute an
// addon; a future reviewed native integration must separately consume it.
type AddonInstallation struct {
	ID             int    `json:"id" gorm:"primaryKey;autoIncrement"`
	AddonReleaseID int    `json:"addonReleaseId" gorm:"column:addon_release_id;uniqueIndex;not null"`
	Status         string `json:"status" gorm:"size:16;not null;default:disabled;index"`
	CreatedAt      int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (AddonInstallation) TableName() string { return "addon_installations" }

// CustomerSupportTicket is intentionally separate from reseller support. A
// customer account can see only its own thread and never becomes a panel role.
type CustomerSupportTicket struct {
	ID                int    `json:"id" gorm:"primaryKey;autoIncrement"`
	CustomerAccountID int    `json:"customerAccountId" gorm:"column:customer_account_id;index;not null"`
	Subject           string `json:"subject" gorm:"size:160;not null"`
	Status            string `json:"status" gorm:"size:16;not null;default:open;index"`
	CreatedAt         int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt         int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (CustomerSupportTicket) TableName() string { return "customer_support_tickets" }

type CustomerSupportMessage struct {
	ID         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TicketID   int    `json:"ticketId" gorm:"column:ticket_id;index;not null"`
	SenderRole string `json:"senderRole" gorm:"column:sender_role;size:16;not null"`
	Message    string `json:"message" gorm:"type:text;not null"`
	CreatedAt  int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (CustomerSupportMessage) TableName() string { return "customer_support_messages" }
