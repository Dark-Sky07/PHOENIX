package model

// ResellerTrafficArchive records a monotonic snapshot of measured usage at a
// client deletion or unassignment boundary. PriorConsumedBytes accumulates
// completed windows and preserved reductions from manual counter corrections.
type ResellerTrafficArchive struct {
	Id             int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ResellerId     int    `json:"resellerId" gorm:"column:reseller_id;uniqueIndex:idx_reseller_traffic_archive_client;index;not null"`
	ClientRecordId int    `json:"clientRecordId" gorm:"column:client_record_id;uniqueIndex:idx_reseller_traffic_archive_client;not null"`
	Email          string `json:"email" gorm:"size:254;not null"`
	// TransferKey identifies a portable archive row imported from another
	// panel. It is deliberately not exposed through normal report responses.
	// Active archives still use the (reseller_id, client_record_id) identity;
	// this key makes historical/tombstone rows idempotent without reusing a
	// source panel's local numeric client ID.
	TransferKey        string `json:"-" gorm:"column:transfer_key;size:255;index"`
	ConsumedBytes      int64  `json:"consumedBytes" gorm:"column:consumed_bytes;not null;default:0"`
	PriorConsumedBytes int64  `json:"priorConsumedBytes" gorm:"column:prior_consumed_bytes;not null;default:0"`
	CreatedAt          int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt          int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ResellerTrafficArchive) TableName() string { return "reseller_traffic_archives" }
