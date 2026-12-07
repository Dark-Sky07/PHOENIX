package service

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"

	"gorm.io/gorm"
)

func (s *ClientService) SyncInbound(tx *gorm.DB, inboundId int, clients []model.Client) error {
	return s.syncInboundWithNativeBoundary(tx, inboundId, clients, false)
}

// SyncInboundPreservingExisting rebuilds only the association rows for an
// imported inbound. Existing ClientRecord rows remain authoritative; clients
// absent from the canonical table are created from the imported payload.
func (s *ClientService) SyncInboundPreservingExisting(tx *gorm.DB, inboundId int, clients []model.Client) error {
	return s.syncInboundWithNativeBoundary(tx, inboundId, clients, true)
}

// syncInboundWithNativeBoundary keeps native sidecar settings deliberately
// credential-only. Generic client data belongs to the canonical clients table;
// allowing SyncInbound to copy a transient client envelope back into a native
// row would either leak quota/subscription metadata into the sidecar contract
// or overwrite those canonical values with zeroes after normalization.
func (s *ClientService) syncInboundWithNativeBoundary(tx *gorm.DB, inboundId int, clients []model.Client, preserveExisting bool) error {
	if tx == nil {
		tx = database.GetDB()
	}
	var inbound model.Inbound
	if err := tx.Where("id = ?", inboundId).Take(&inbound).Error; err != nil {
		return err
	}
	if !isNativeProtocol(inbound.Protocol) {
		return s.syncInbound(tx, inboundId, clients, preserveExisting, nil)
	}

	// Keep the caller's generic client payload only for creating a previously
	// unseen canonical record. It is never written back to the sidecar row, and
	// it must never overwrite an existing canonical record: settings.clients is
	// deliberately only a per-inbound credential envelope.
	canonicalClients := append([]model.Client(nil), clients...)
	for i := range canonicalClients {
		if strings.TrimSpace(canonicalClients[i].Email) != "" && strings.TrimSpace(canonicalClients[i].SubID) == "" {
			canonicalClients[i].SubID = uuid.NewString()
		}
	}

	// Bulk/transfer paths can stage a generic model.Client payload in the
	// settings JSON. Canonicalize it before rebuilding associations, so every
	// persistence path obeys the exact same closed sidecar boundary.
	if err := normalizeNativeInboundSettings(&inbound); err != nil {
		return err
	}
	if err := tx.Model(&model.Inbound{}).Where("id = ?", inboundId).Updates(map[string]any{
		"settings":        inbound.Settings,
		"stream_settings": inbound.StreamSettings,
		"sniffing":        inbound.Sniffing,
	}).Error; err != nil {
		return err
	}
	// Client records are authoritative for quotas, subscriptions, groups and
	// lifecycle state. The native list supplies only per-inbound credentials,
	// therefore existing records must never be rewritten from it. New records
	// do retain the complete caller payload so a client created through the
	// normal service API does not lose its subscription and quota metadata.
	return s.syncInbound(tx, inboundId, canonicalClients, true, nil)
}

// syncNodeInbound preserves canonical reseller-owned records while maintaining
// node links. Remote snapshot metadata is not authority to rewrite their
// credentials, renewal schedule or quota.
func (s *ClientService) syncNodeInbound(tx *gorm.DB, inboundId int, clients []model.Client) error {
	keys := make([]string, 0, len(clients))
	for _, client := range clients {
		if key := transferEmailKey(client.Email); key != "" {
			keys = append(keys, key)
		}
	}
	protected := make(map[string]bool)
	for _, batch := range chunkStrings(keys, sqlInChunk) {
		var mappings []model.ResellerClient
		if err := tx.Where("LOWER(TRIM(email)) IN ?", batch).Find(&mappings).Error; err != nil {
			return err
		}
		for _, mapping := range mappings {
			protected[transferEmailKey(mapping.Email)] = true
		}
	}
	return s.syncInbound(tx, inboundId, clients, false, protected)
}

func (s *ClientService) syncInbound(tx *gorm.DB, inboundId int, clients []model.Client, preserveExisting bool, protected map[string]bool) error {
	if tx == nil {
		tx = database.GetDB()
	}

	var inbound model.Inbound
	if err := tx.Select("protocol").Where("id = ?", inboundId).Take(&inbound).Error; err == nil {
		switch inbound.Protocol {
		case model.MASQUE:
			for _, client := range clients {
				if strings.Contains(client.Email, ":") {
					return fmt.Errorf("MASQUE: client email %q cannot contain \":\"", client.Email)
				}
			}
		case model.TUIC:
			seenUUID := make(map[uuid.UUID]string, len(clients))
			for _, client := range clients {
				if client.ID == "" {
					continue
				}
				parsedID, parseErr := uuid.Parse(client.ID)
				if parseErr != nil {
					return fmt.Errorf("TUIC: invalid client UUID")
				}
				if email, exists := seenUUID[parsedID]; exists && !strings.EqualFold(email, client.Email) {
					return fmt.Errorf("TUIC: duplicate client UUID within inbound")
				}
				seenUUID[parsedID] = client.Email
			}
		}
	}

	if err := tx.Where("inbound_id = ?", inboundId).Delete(&model.ClientInbound{}).Error; err != nil {
		return err
	}

	emails := make([]string, 0, len(clients))
	seen := make(map[string]struct{}, len(clients))
	for i := range clients {
		email := strings.TrimSpace(clients[i].Email)
		if email == "" {
			continue
		}
		clients[i].Email = email
		key := strings.ToLower(email)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		emails = append(emails, email)
	}

	existing := make(map[string]*model.ClientRecord, len(emails))
	const selectChunk = 400
	for start := 0; start < len(emails); start += selectChunk {
		end := min(start+selectChunk, len(emails))
		var rows []model.ClientRecord
		keys := make([]string, 0, end-start)
		for _, email := range emails[start:end] {
			keys = append(keys, strings.ToLower(email))
		}
		if err := tx.Where("LOWER(TRIM(email)) IN ?", keys).Find(&rows).Error; err != nil {
			return err
		}
		for i := range rows {
			existing[strings.ToLower(strings.TrimSpace(rows[i].Email))] = &rows[i]
		}
	}

	idByEmail := make(map[string]int, len(emails))
	pending := make(map[string]*model.ClientRecord, len(emails))
	toCreate := make([]*model.ClientRecord, 0, len(emails))
	for i := range clients {
		email := strings.TrimSpace(clients[i].Email)
		if email == "" {
			continue
		}

		key := strings.ToLower(email)
		incoming := clients[i].ToRecord()
		row, ok := existing[key]
		if !ok {
			if _, dup := pending[key]; !dup {
				pending[key] = incoming
				toCreate = append(toCreate, incoming)
			}
			continue
		}

		idByEmail[key] = row.Id
		if preserveExisting || protected[transferEmailKey(email)] {
			continue
		}

		before := *row
		if incoming.UUID != "" {
			row.UUID = incoming.UUID
		}
		if incoming.Password != "" {
			row.Password = incoming.Password
		}
		if incoming.Auth != "" {
			row.Auth = incoming.Auth
		}
		row.Flow = incoming.Flow
		if incoming.Security != "" {
			row.Security = incoming.Security
		}
		// WireGuard-family credentials are stored in the canonical client row
		// as well as in each inbound settings blob. Preserve an existing
		// identity's first address when it is attached to multiple tunnel
		// inbounds; the hydrate endpoint exposes the authoritative per-inbound
		// address map, so a later AmneziaWG sync must not overwrite a native
		// WireGuard address (or vice versa).
		if incoming.PrivateKey != "" {
			row.PrivateKey = incoming.PrivateKey
		}
		if incoming.PublicKey != "" {
			row.PublicKey = incoming.PublicKey
		}
		if row.AllowedIPs == "" && incoming.AllowedIPs != "" {
			row.AllowedIPs = incoming.AllowedIPs
		}
		if incoming.PreSharedKey != "" {
			row.PreSharedKey = incoming.PreSharedKey
		}
		if incoming.KeepAlive > 0 {
			row.KeepAlive = incoming.KeepAlive
		}
		if incoming.ForwardedPorts != "" {
			row.ForwardedPorts = incoming.ForwardedPorts
		}
		if incoming.Reverse != "" {
			row.Reverse = incoming.Reverse
		}
		row.SubID = incoming.SubID
		row.LimitIP = incoming.LimitIP
		row.TotalGB = incoming.TotalGB
		row.ExpiryTime = incoming.ExpiryTime
		row.Enable = incoming.Enable
		row.TgID = incoming.TgID
		if incoming.Group != "" {
			row.Group = incoming.Group
		}
		row.Comment = incoming.Comment
		row.Reset = incoming.Reset
		row.LimitDevice = incoming.LimitDevice
		row.RenewalMode = incoming.RenewalMode
		row.RenewalDay = incoming.RenewalDay
		row.ActivateBefore = incoming.ActivateBefore
		if incoming.CreatedAt > 0 && (row.CreatedAt == 0 || incoming.CreatedAt < row.CreatedAt) {
			row.CreatedAt = incoming.CreatedAt
		}
		preservedUpdatedAt := max(incoming.UpdatedAt, row.UpdatedAt)
		row.UpdatedAt = preservedUpdatedAt

		if *row == before {
			continue
		}
		if err := tx.Save(row).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.ClientRecord{}).
			Where("id = ?", row.Id).
			UpdateColumn("updated_at", preservedUpdatedAt).Error; err != nil {
			return err
		}
	}

	if len(toCreate) > 0 {
		if err := tx.CreateInBatches(toCreate, 200).Error; err != nil {
			return err
		}
		for _, rec := range toCreate {
			idByEmail[strings.ToLower(strings.TrimSpace(rec.Email))] = rec.Id
		}
	}

	links := make([]model.ClientInbound, 0, len(clients))
	linked := make(map[int]struct{}, len(clients))
	for i := range clients {
		email := strings.TrimSpace(clients[i].Email)
		if email == "" {
			continue
		}
		id, ok := idByEmail[strings.ToLower(email)]
		if !ok {
			continue
		}
		if _, dup := linked[id]; dup {
			continue
		}
		linked[id] = struct{}{}
		links = append(links, model.ClientInbound{
			ClientId:     id,
			InboundId:    inboundId,
			FlowOverride: clients[i].Flow,
		})
	}
	if len(links) > 0 {
		if err := tx.CreateInBatches(links, 200).Error; err != nil {
			return err
		}
	}

	affected := map[int]struct{}{inboundId: {}}
	wantedIds := make([]int, 0, len(linked))
	for id := range linked {
		wantedIds = append(wantedIds, id)
	}
	if len(wantedIds) > 0 {
		var inboundIDs []int
		if err := tx.Model(&model.ClientInbound{}).Distinct("inbound_id").Where("client_id IN ?", wantedIds).Pluck("inbound_id", &inboundIDs).Error; err != nil {
			return err
		}
		for _, id := range inboundIDs {
			affected[id] = struct{}{}
		}
	}
	affectedIDs := make([]int, 0, len(affected))
	for id := range affected {
		affectedIDs = append(affectedIDs, id)
	}
	if len(affectedIDs) > 0 {
		var duplicates int64
		err := tx.Raw(`SELECT COUNT(*) FROM (
            SELECT ci.inbound_id, LOWER(c.uuid) FROM clients c
            JOIN client_inbounds ci ON ci.client_id = c.id
            JOIN inbounds i ON i.id = ci.inbound_id
            WHERE i.protocol = ? AND c.uuid <> '' AND ci.inbound_id IN ?
            GROUP BY ci.inbound_id, LOWER(c.uuid) HAVING COUNT(*) > 1
        ) AS duplicate_uuids`, model.TUIC, affectedIDs).Scan(&duplicates).Error
		if err != nil {
			return err
		}
		if duplicates > 0 {
			return fmt.Errorf("TUIC: duplicate client UUID within inbound")
		}
	}
	return nil
}

func (s *ClientService) DetachInbound(tx *gorm.DB, inboundId int) error {
	if tx == nil {
		tx = database.GetDB()
	}
	return tx.Where("inbound_id = ?", inboundId).Delete(&model.ClientInbound{}).Error
}

func (s *ClientService) ListForInbound(tx *gorm.DB, inboundId int) ([]model.Client, error) {
	if tx == nil {
		tx = database.GetDB()
	}
	type joinedRow struct {
		model.ClientRecord
		FlowOverride string
	}
	var rows []joinedRow
	err := tx.Table("clients").
		Select("clients.*, client_inbounds.flow_override AS flow_override").
		Joins("JOIN client_inbounds ON client_inbounds.client_id = clients.id").
		Where("client_inbounds.inbound_id = ?", inboundId).
		Order("clients.id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make([]model.Client, 0, len(rows))
	for i := range rows {
		c := rows[i].ToClient()
		c.Flow = rows[i].FlowOverride
		out = append(out, *c)
	}
	return out, nil
}
