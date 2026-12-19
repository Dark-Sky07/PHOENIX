package model

// CloudflareTunnelConnector is one locally supervised Cloudflare named tunnel.
// Credentials are AES-GCM encrypted by the panel service and deliberately have
// no JSON tag, so API responses and audit payloads can never disclose them.
//
// A connector can serve several hostnames through CloudflareTunnelRoute rows;
// cloudflared runs once per connector and receives one generated ingress
// configuration containing all enabled routes.
type CloudflareTunnelConnector struct {
	ID                   int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name                 string `json:"name" gorm:"size:64;uniqueIndex;not null"`
	TunnelID             string `json:"tunnelId" gorm:"column:tunnel_id;size:36;uniqueIndex;not null"`
	CredentialsEncrypted string `json:"-" gorm:"column:credentials_encrypted;type:text;not null"`
	// Do not declare a GORM default here: GORM omits false-valued fields when a
	// default tag is present, which would turn an explicitly disabled connector
	// into an enabled one on insert.
	Enabled bool `json:"enabled" gorm:"not null;index"`
	// Runtime observations are panel-local evidence from the supervised
	// connector. They are reset on panel startup, rather than being treated as
	// a durable claim that a prior process is still connected.
	Status         string `json:"status" gorm:"size:24;not null;default:stopped;index"`
	PID            int    `json:"pid" gorm:"column:pid"`
	LastError      string `json:"lastError" gorm:"size:512"`
	LastObservedAt int64  `json:"lastObservedAt" gorm:"column:last_observed_at"`
	CreatedAt      int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (CloudflareTunnelConnector) TableName() string { return "cloudflare_tunnel_connectors" }

// CloudflareTunnelRoute binds exactly one Cloudflare public hostname to one
// local Xray inbound. PreviousListen is an encrypted-origin-independent
// safety record: while a strict route exists, the inbound is loopback-bound;
// after the final route is explicitly removed the panel can restore the
// operator's prior listener value.
type CloudflareTunnelRoute struct {
	ID          int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ConnectorID int    `json:"connectorId" gorm:"column:connector_id;not null;index;uniqueIndex:idx_cloudflare_tunnel_connector_hostname,priority:1"`
	InboundID   int    `json:"inboundId" gorm:"column:inbound_id;not null;index"`
	Hostname    string `json:"hostname" gorm:"size:253;not null;uniqueIndex:idx_cloudflare_tunnel_hostname;uniqueIndex:idx_cloudflare_tunnel_connector_hostname,priority:2"`
	Remark      string `json:"remark" gorm:"size:96"`
	// The initial pre-tunnel inbound listener. It is copied to every route for
	// an inbound so deletion order cannot accidentally expose the origin.
	PreviousListen string `json:"-" gorm:"column:previous_listen;size:253"`
	// A route is deliberately created disabled until Xray has restarted with its
	// loopback listener. As above, no GORM default may mask that explicit false.
	Enabled   bool  `json:"enabled" gorm:"not null;index"`
	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (CloudflareTunnelRoute) TableName() string { return "cloudflare_tunnel_routes" }
