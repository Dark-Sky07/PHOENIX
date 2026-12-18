package model

// DirectAccessFailoverGroup is an explicit, operator-confirmed same-location
// fallback set for one local inbound. It stores only Xray tags and operational
// state: WireGuard keys, peer addresses and raw outbound settings remain in the
// Xray template and are never copied here.
//
// A group is inert until Enabled is set by the explicit activation workflow.
// Activation replaces exactly one fixed inbound routing rule with a managed
// Xray balancer; later failovers use the running-core balancer API and never
// rewrite WireGuard settings or restart an external tunnel.
type DirectAccessFailoverGroup struct {
	ID                  int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Location            string `json:"location" gorm:"size:96;not null"`
	InboundTag          string `json:"inboundTag" gorm:"size:128;not null;uniqueIndex"`
	PrimaryOutboundTag  string `json:"primaryOutboundTag" gorm:"size:128;not null"`
	BackupOutboundTags  string `json:"-" gorm:"type:text;not null"` // JSON string array
	BalancerTag         string `json:"balancerTag" gorm:"size:128;not null;uniqueIndex"`
	VerifiedCountryCode string `json:"verifiedCountryCode" gorm:"size:8"`
	Enabled             bool   `json:"enabled" gorm:"not null;default:false;index"`
	ActiveOutboundTag   string `json:"activeOutboundTag" gorm:"size:128"`
	ConsecutiveFailures int    `json:"consecutiveFailures" gorm:"not null;default:0"`
	LastHealthCheckAt   int64  `json:"lastHealthCheckAt"`
	LastFailoverAt      int64  `json:"lastFailoverAt"`
	LastError           string `json:"lastError" gorm:"size:512"`
	CreatedAt           int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt           int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (DirectAccessFailoverGroup) TableName() string { return "direct_access_failover_groups" }
