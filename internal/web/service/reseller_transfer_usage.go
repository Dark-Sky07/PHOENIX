package service

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ResellerTransferUsage is the accounting part of a V3 reseller transfer.
// Counter rows are keyed by email rather than database IDs because the latter
// are local to a panel. Global rows retain their master GUID so their MAX
// overlay remains identical after a move. Archive rows include a stable key
// for this transfer file; that key lets a historical (already deleted) client
// be imported idempotently without reusing a source database primary key.
type ResellerTransferUsage struct {
	TransferID    string                           `json:"transferId"`
	ClientTraffic []ResellerTransferClientTraffic  `json:"clientTraffic"`
	GlobalTraffic []ResellerTransferGlobalTraffic  `json:"globalTraffic"`
	Archives      []ResellerTransferTrafficArchive `json:"archives"`
}

type ResellerTransferClientTraffic struct {
	Email      string `json:"email"`
	Up         int64  `json:"up"`
	Down       int64  `json:"down"`
	LastOnline int64  `json:"lastOnline"`
}

type ResellerTransferGlobalTraffic struct {
	MasterGuid string `json:"masterGuid"`
	Email      string `json:"email"`
	Up         int64  `json:"up"`
	Down       int64  `json:"down"`
	UpdatedAt  int64  `json:"updatedAt"`
}

type ResellerTransferTrafficArchive struct {
	// Key is opaque and stable for a particular export file. It is not derived
	// from the destination reseller ID, which is necessarily different.
	Key                string `json:"key"`
	Email              string `json:"email"`
	CurrentClient      bool   `json:"currentClient"`
	ConsumedBytes      int64  `json:"consumedBytes"`
	PriorConsumedBytes int64  `json:"priorConsumedBytes"`
	CreatedAt          int64  `json:"createdAt"`
	UpdatedAt          int64  `json:"updatedAt"`
}

func transferUsageEmailKeys(emails map[string]struct{}) []string {
	keys := make([]string, 0, len(emails))
	for email := range emails {
		if key := transferEmailKey(email); key != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// exportResellerTransferUsage reads the three accounting stores while holding
// the serialized traffic-writer boundary. This prevents a reset/traffic flush
// from producing a mixed counter/archive snapshot in one portable file.
func exportResellerTransferUsage(resellerID int, emails map[string]struct{}) (*ResellerTransferUsage, error) {
	if resellerID <= 0 {
		return nil, errors.New("reseller is required")
	}
	keys := transferUsageEmailKeys(emails)
	usage := &ResellerTransferUsage{
		TransferID:    uuid.NewString(),
		ClientTraffic: make([]ResellerTransferClientTraffic, 0, len(keys)),
		GlobalTraffic: make([]ResellerTransferGlobalTraffic, 0),
		Archives:      make([]ResellerTransferTrafficArchive, 0),
	}
	err := submitTrafficWrite(func() error {
		return database.GetDB().Transaction(func(tx *gorm.DB) error {
			localByEmail := make(map[string]xray.ClientTraffic, len(keys))
			for _, batch := range chunkStrings(keys, sqlInChunk) {
				var rows []xray.ClientTraffic
				if err := tx.Where("LOWER(TRIM(email)) IN ?", batch).Find(&rows).Error; err != nil {
					return err
				}
				for _, row := range rows {
					key := transferEmailKey(row.Email)
					if row.Up < 0 || row.Down < 0 {
						return errors.New("negative reseller client traffic requires reconciliation")
					}
					if _, duplicate := localByEmail[key]; duplicate {
						return errors.New("ambiguous reseller client traffic requires reconciliation")
					}
					localByEmail[key] = row
				}
			}
			// A missing local row means zero measured local usage. Explicitly
			// serialize that zero so import can distinguish it from an omitted
			// client and protect exact accounting on retries.
			for _, key := range keys {
				row := localByEmail[key]
				usage.ClientTraffic = append(usage.ClientTraffic, ResellerTransferClientTraffic{
					Email: row.Email, Up: row.Up, Down: row.Down, LastOnline: row.LastOnline,
				})
				if usage.ClientTraffic[len(usage.ClientTraffic)-1].Email == "" {
					usage.ClientTraffic[len(usage.ClientTraffic)-1].Email = key
				}
			}

			globalSeen := make(map[string]struct{})
			for _, batch := range chunkStrings(keys, sqlInChunk) {
				var rows []model.ClientGlobalTraffic
				if err := tx.Where("LOWER(TRIM(email)) IN ?", batch).Find(&rows).Error; err != nil {
					return err
				}
				for _, row := range rows {
					if row.Up < 0 || row.Down < 0 || strings.TrimSpace(row.MasterGuid) == "" {
						return errors.New("invalid reseller global traffic requires reconciliation")
					}
					identity := row.MasterGuid + "\x00" + transferEmailKey(row.Email)
					if _, duplicate := globalSeen[identity]; duplicate {
						return errors.New("ambiguous reseller global traffic requires reconciliation")
					}
					globalSeen[identity] = struct{}{}
					usage.GlobalTraffic = append(usage.GlobalTraffic, ResellerTransferGlobalTraffic{
						MasterGuid: row.MasterGuid, Email: row.Email, Up: row.Up, Down: row.Down, UpdatedAt: row.UpdatedAt,
					})
				}
			}

			currentIDs := make(map[int]struct{}, len(keys))
			if len(keys) > 0 {
				var records []model.ClientRecord
				for _, batch := range chunkStrings(keys, sqlInChunk) {
					var page []model.ClientRecord
					if err := tx.Select("id").Where("LOWER(TRIM(email)) IN ?", batch).Find(&page).Error; err != nil {
						return err
					}
					records = append(records, page...)
				}
				for _, record := range records {
					currentIDs[record.Id] = struct{}{}
				}
			}
			var archives []model.ResellerTrafficArchive
			if err := tx.Where("reseller_id = ?", resellerID).Order("id ASC").Find(&archives).Error; err != nil {
				return err
			}
			for _, archive := range archives {
				if archive.ConsumedBytes < 0 || archive.PriorConsumedBytes < 0 || strings.TrimSpace(archive.Email) == "" {
					return errors.New("invalid reseller traffic archive requires reconciliation")
				}
				_, current := currentIDs[archive.ClientRecordId]
				usage.Archives = append(usage.Archives, ResellerTransferTrafficArchive{
					Key:                fmt.Sprintf("reseller-transfer/%s/archive/%d", usage.TransferID, archive.Id),
					Email:              archive.Email,
					CurrentClient:      current,
					ConsumedBytes:      archive.ConsumedBytes,
					PriorConsumedBytes: archive.PriorConsumedBytes,
					CreatedAt:          archive.CreatedAt,
					UpdatedAt:          archive.UpdatedAt,
				})
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(usage.GlobalTraffic, func(i, j int) bool {
		left := usage.GlobalTraffic[i].MasterGuid + "\x00" + transferEmailKey(usage.GlobalTraffic[i].Email)
		right := usage.GlobalTraffic[j].MasterGuid + "\x00" + transferEmailKey(usage.GlobalTraffic[j].Email)
		return left < right
	})
	return usage, nil
}

func validateResellerTransferUsage(envelope ResellerTransferEnvelope) error {
	usage := envelope.Usage
	if usage == nil || strings.TrimSpace(usage.TransferID) == "" || len(usage.TransferID) > 255 {
		return errors.New("V3 reseller transfer usage is missing or invalid")
	}
	if len(usage.ClientTraffic) != len(envelope.Clients) || len(usage.ClientTraffic) > maxTransferClients ||
		len(usage.GlobalTraffic) > maxTransferClients*20 || len(usage.Archives) > maxTransferClients*4 {
		return errors.New("reseller transfer usage has an invalid size")
	}
	clientEmails := make(map[string]struct{}, len(envelope.Clients))
	for _, entry := range envelope.Clients {
		key := transferEmailKey(entry.Client.Email)
		if key == "" {
			return errors.New("reseller transfer usage has a client without an email")
		}
		clientEmails[key] = struct{}{}
	}
	trafficSeen := make(map[string]struct{}, len(usage.ClientTraffic))
	for _, row := range usage.ClientTraffic {
		key := transferEmailKey(row.Email)
		if _, owned := clientEmails[key]; !owned || row.Up < 0 || row.Down < 0 {
			return errors.New("reseller transfer contains invalid client usage")
		}
		if _, duplicate := trafficSeen[key]; duplicate {
			return errors.New("reseller transfer contains duplicate client usage")
		}
		trafficSeen[key] = struct{}{}
	}
	globalSeen := make(map[string]struct{}, len(usage.GlobalTraffic))
	for _, row := range usage.GlobalTraffic {
		key := transferEmailKey(row.Email)
		identity := strings.TrimSpace(row.MasterGuid) + "\x00" + key
		if _, owned := clientEmails[key]; !owned || strings.TrimSpace(row.MasterGuid) == "" || row.Up < 0 || row.Down < 0 {
			return errors.New("reseller transfer contains invalid global usage")
		}
		if _, duplicate := globalSeen[identity]; duplicate {
			return errors.New("reseller transfer contains duplicate global usage")
		}
		globalSeen[identity] = struct{}{}
	}
	archiveSeen := make(map[string]struct{}, len(usage.Archives))
	archiveKeyPrefix := "reseller-transfer/" + usage.TransferID + "/archive/"
	for _, archive := range usage.Archives {
		key := strings.TrimSpace(archive.Key)
		if key == "" || len(key) > 255 || !strings.HasPrefix(key, archiveKeyPrefix) || transferEmailKey(archive.Email) == "" || archive.ConsumedBytes < 0 || archive.PriorConsumedBytes < 0 {
			return errors.New("reseller transfer contains invalid archived usage")
		}
		if archive.CurrentClient {
			if _, owned := clientEmails[transferEmailKey(archive.Email)]; !owned {
				return errors.New("reseller transfer archive current client is outside the transfer")
			}
		}
		if _, duplicate := archiveSeen[key]; duplicate {
			return errors.New("reseller transfer contains duplicate archived usage")
		}
		archiveSeen[key] = struct{}{}
	}
	return nil
}

func usageEqualArchive(archive model.ResellerTrafficArchive, wanted ResellerTransferTrafficArchive) bool {
	return archive.Email == wanted.Email && archive.ConsumedBytes == wanted.ConsumedBytes &&
		archive.PriorConsumedBytes == wanted.PriorConsumedBytes
}

// restoreResellerTransferUsage applies a V3 snapshot transactionally. It never
// lowers or overwrites non-zero destination accounting: such a collision means
// the destination has independently collected usage, so the import fails with
// no accounting writes instead of silently corrupting either panel's history.
func restoreResellerTransferUsage(resellerID int, envelope ResellerTransferEnvelope) error {
	if envelope.Usage == nil {
		return nil
	}
	return submitTrafficWrite(func() error {
		return database.GetDB().Transaction(func(tx *gorm.DB) error {
			usage := envelope.Usage
			clientIDs := make(map[string]int, len(envelope.Clients))
			clientEmails := make([]string, 0, len(envelope.Clients))
			for _, entry := range envelope.Clients {
				key := transferEmailKey(entry.Client.Email)
				var records []model.ClientRecord
				if err := tx.Where("LOWER(TRIM(email)) = ?", key).Find(&records).Error; err != nil {
					return err
				}
				if len(records) != 1 {
					return fmt.Errorf("imported client %q is missing or ambiguous for usage restoration", entry.Client.Email)
				}
				clientIDs[key] = records[0].Id
				clientEmails = append(clientEmails, key)
			}

			wantedTraffic := make(map[string]ResellerTransferClientTraffic, len(usage.ClientTraffic))
			for _, row := range usage.ClientTraffic {
				wantedTraffic[transferEmailKey(row.Email)] = row
			}
			var destinationTraffic []xray.ClientTraffic
			for _, batch := range chunkStrings(clientEmails, sqlInChunk) {
				var page []xray.ClientTraffic
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("LOWER(TRIM(email)) IN ?", batch).Find(&page).Error; err != nil {
					return err
				}
				destinationTraffic = append(destinationTraffic, page...)
			}
			if len(destinationTraffic) != len(clientEmails) {
				return errors.New("destination client traffic is incomplete; usage was not overwritten")
			}
			seenTraffic := make(map[string]struct{}, len(destinationTraffic))
			for _, row := range destinationTraffic {
				key := transferEmailKey(row.Email)
				wanted, ok := wantedTraffic[key]
				if !ok || row.Up < 0 || row.Down < 0 {
					return errors.New("destination client traffic conflicts with this transfer")
				}
				if _, duplicate := seenTraffic[key]; duplicate {
					return errors.New("destination client traffic is ambiguous")
				}
				seenTraffic[key] = struct{}{}
				if (row.Up != 0 || row.Down != 0 || row.LastOnline != 0) &&
					(row.Up != wanted.Up || row.Down != wanted.Down || row.LastOnline != wanted.LastOnline) {
					return fmt.Errorf("destination usage for client %q conflicts with this transfer", row.Email)
				}
			}

			wantedGlobals := make(map[string]ResellerTransferGlobalTraffic, len(usage.GlobalTraffic))
			for _, row := range usage.GlobalTraffic {
				wantedGlobals[row.MasterGuid+"\x00"+transferEmailKey(row.Email)] = row
			}
			var destinationGlobals []model.ClientGlobalTraffic
			for _, batch := range chunkStrings(clientEmails, sqlInChunk) {
				var page []model.ClientGlobalTraffic
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("LOWER(TRIM(email)) IN ?", batch).Find(&page).Error; err != nil {
					return err
				}
				destinationGlobals = append(destinationGlobals, page...)
			}
			for _, row := range destinationGlobals {
				identity := row.MasterGuid + "\x00" + transferEmailKey(row.Email)
				wanted, ok := wantedGlobals[identity]
				if !ok || row.Up != wanted.Up || row.Down != wanted.Down {
					return fmt.Errorf("destination global usage for client %q conflicts with this transfer", row.Email)
				}
			}

			var existingArchives []model.ResellerTrafficArchive
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("reseller_id = ?", resellerID).Find(&existingArchives).Error; err != nil {
				return err
			}
			archiveByClient := make(map[int]model.ResellerTrafficArchive, len(existingArchives))
			archiveByKey := make(map[string]model.ResellerTrafficArchive, len(existingArchives))
			for _, archive := range existingArchives {
				archiveByClient[archive.ClientRecordId] = archive
				if archive.TransferKey != "" {
					archiveByKey[archive.TransferKey] = archive
				}
			}
			wantedCurrent := make(map[int]ResellerTransferTrafficArchive)
			for _, archive := range usage.Archives {
				if archive.CurrentClient {
					clientID := clientIDs[transferEmailKey(archive.Email)]
					if previous, duplicate := wantedCurrent[clientID]; duplicate && previous.Key != archive.Key {
						return errors.New("multiple transfer archives refer to one current client")
					}
					wantedCurrent[clientID] = archive
				}
			}
			for clientID, existing := range archiveByClient {
				if clientID <= 0 {
					// Tombstone archives are matched by their opaque transfer key
					// below; their virtual local ID is not portable.
					continue
				}
				wanted, present := wantedCurrent[clientID]
				if !present || !usageEqualArchive(existing, wanted) {
					return errors.New("destination archived usage conflicts with this transfer")
				}
			}

			// All collision checks passed. Updating local counters before creating
			// global rows means any later failure rolls the whole accounting
			// restore back in this transaction.
			for _, row := range destinationTraffic {
				wanted := wantedTraffic[transferEmailKey(row.Email)]
				if err := tx.Model(&xray.ClientTraffic{}).Where("id = ?", row.Id).Updates(map[string]any{
					"up": wanted.Up, "down": wanted.Down, "last_online": wanted.LastOnline,
				}).Error; err != nil {
					return err
				}
			}
			for _, wanted := range usage.GlobalTraffic {
				identity := wanted.MasterGuid + "\x00" + transferEmailKey(wanted.Email)
				if _, present := wantedGlobals[identity]; !present { // defensive; validation already checked
					return errors.New("invalid transfer global usage")
				}
				var existing model.ClientGlobalTraffic
				err := tx.Where("master_guid = ? AND LOWER(TRIM(email)) = ?", wanted.MasterGuid, transferEmailKey(wanted.Email)).First(&existing).Error
				if err == nil {
					continue
				}
				if !database.IsNotFound(err) && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				if err := tx.Create(&model.ClientGlobalTraffic{
					MasterGuid: wanted.MasterGuid, Email: wanted.Email, Up: wanted.Up, Down: wanted.Down, UpdatedAt: wanted.UpdatedAt,
				}).Error; err != nil {
					return err
				}
			}

			minArchiveID := 0
			for _, archive := range existingArchives {
				if archive.ClientRecordId < minArchiveID {
					minArchiveID = archive.ClientRecordId
				}
			}
			for _, wanted := range usage.Archives {
				if existing, found := archiveByKey[wanted.Key]; found {
					if !usageEqualArchive(existing, wanted) {
						return errors.New("destination archived usage conflicts with this transfer")
					}
					continue
				}
				clientID := 0
				if wanted.CurrentClient {
					clientID = clientIDs[transferEmailKey(wanted.Email)]
					if existing, found := archiveByClient[clientID]; found {
						if !usageEqualArchive(existing, wanted) {
							return errors.New("destination archived usage conflicts with this transfer")
						}
						if err := tx.Model(&model.ResellerTrafficArchive{}).Where("id = ?", existing.Id).Update("transfer_key", wanted.Key).Error; err != nil {
							return err
						}
						archiveByKey[wanted.Key] = existing
						continue
					}
				} else {
					if minArchiveID == -int(^uint(0)>>1)-1 {
						return errors.New("cannot allocate imported archived usage identity")
					}
					minArchiveID--
					clientID = minArchiveID
				}
				row := model.ResellerTrafficArchive{
					ResellerId: resellerID, ClientRecordId: clientID, Email: wanted.Email, TransferKey: wanted.Key,
					ConsumedBytes: wanted.ConsumedBytes, PriorConsumedBytes: wanted.PriorConsumedBytes,
					CreatedAt: wanted.CreatedAt, UpdatedAt: wanted.UpdatedAt,
				}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				archiveByClient[clientID] = row
				archiveByKey[wanted.Key] = row
			}
			return nil
		})
	})
}
