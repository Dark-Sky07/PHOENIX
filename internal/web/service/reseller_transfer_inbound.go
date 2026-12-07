package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

// ResellerTransferInboundConfig is the listener-only part of an inbound. It
// deliberately omits database IDs, owner IDs, traffic counters, client stats,
// node IDs and last-reset state. Node assignments are panel-local; a restored
// inbound is therefore created locally on the destination panel.
type ResellerTransferInboundConfig struct {
	Remark            string         `json:"remark"`
	SubSortIndex      int            `json:"subSortIndex"`
	Enable            bool           `json:"enable"`
	Total             int64          `json:"total"`
	ExpiryTime        int64          `json:"expiryTime"`
	TrafficReset      string         `json:"trafficReset"`
	Listen            string         `json:"listen"`
	Port              int            `json:"port"`
	Protocol          model.Protocol `json:"protocol"`
	Settings          string         `json:"settings"`
	StreamSettings    string         `json:"streamSettings"`
	Tag               string         `json:"tag"`
	Sniffing          string         `json:"sniffing"`
	ShareAddrStrategy string         `json:"shareAddrStrategy"`
	ShareAddr         string         `json:"shareAddr"`
	OriginNodeGuid    string         `json:"originNodeGuid,omitempty"`
}

// ResellerTransferInboundDefinition pairs a portable identity with the full
// non-client listener configuration needed to recreate it. Its Ref is also
// retained separately in the envelope's Inbounds list for V1-compatible
// attachment handling.
type ResellerTransferInboundDefinition struct {
	Ref      ClientTransferInboundRef      `json:"ref"`
	Inbound  ResellerTransferInboundConfig `json:"inbound"`
	Assigned bool                          `json:"assigned"`
}

// ResellerTransferFallback is the portable portion of a fallback rule whose
// master (and, when applicable, child) is explicitly assigned to the reseller.
// Rules pointing at unassigned children are deliberately not exported: copying
// them would capture another tenant's listener relationship.
type ResellerTransferFallback struct {
	Master    ClientTransferInboundRef  `json:"master"`
	Child     *ClientTransferInboundRef `json:"child,omitempty"`
	Name      string                    `json:"name,omitempty"`
	Alpn      string                    `json:"alpn,omitempty"`
	Path      string                    `json:"path,omitempty"`
	Dest      string                    `json:"dest,omitempty"`
	Xver      int                       `json:"xver,omitempty"`
	SortOrder int                       `json:"sortOrder,omitempty"`
}

type resellerTransferInboundImportResult struct {
	ids                []int
	created            int
	reused             int
	repairedOwner      int
	restart            bool
	createdID          []int
	createdFallbackIDs []int
}

func sanitizeResellerTransferClient(client *model.Client) {
	if client == nil {
		return
	}
	// Telegram identity and subscription request metadata are local delivery /
	// session state. A transfer contains account configuration, not a route to
	// contact the source reseller's customer.
	client.TgID = 0
	client.SubLastUpdatedAt = 0
	client.SubLastUserAgent = ""
}

func resellerTransferInboundConfigFromModel(inbound *model.Inbound, nativeClients []model.Client) (ResellerTransferInboundConfig, error) {
	if inbound == nil {
		return ResellerTransferInboundConfig{}, errors.New("inbound is required")
	}
	// Mirror the normalization performed by AddInbound. This lets a V2 file be
	// re-imported without treating persisted defaults (for example subSortIndex
	// or shareAddrStrategy) as a conflicting configuration.
	normalized := *inbound
	normalized.SubSortIndex = normalizeSubSortIndex(normalized.SubSortIndex)
	if err := normalizeInboundShareAddressStrict(&normalized); err != nil {
		return ResellerTransferInboundConfig{}, err
	}
	settings, err := resellerTransferInboundSettings(normalized.Settings, nativeClients)
	if err != nil {
		return ResellerTransferInboundConfig{}, fmt.Errorf("inbound %q settings: %w", normalized.Tag, err)
	}
	return ResellerTransferInboundConfig{
		Remark:            normalized.Remark,
		SubSortIndex:      normalized.SubSortIndex,
		Enable:            normalized.Enable,
		Total:             normalized.Total,
		ExpiryTime:        normalized.ExpiryTime,
		TrafficReset:      normalized.TrafficReset,
		Listen:            normalized.Listen,
		Port:              normalized.Port,
		Protocol:          normalized.Protocol,
		Settings:          settings,
		StreamSettings:    normalized.StreamSettings,
		Tag:               normalized.Tag,
		Sniffing:          normalized.Sniffing,
		ShareAddrStrategy: normalized.ShareAddrStrategy,
		ShareAddr:         normalized.ShareAddr,
		OriginNodeGuid:    normalized.OriginNodeGuid,
	}, nil
}

// resellerTransferInboundSettings removes every generic inbound client from a
// listener definition. Native sidecar protocols require a non-empty clients
// array even while being persisted, so they receive only the transfer's
// explicitly owned client entries. Those entries are already present in the
// envelope's Clients section and are checked again before import.
func resellerTransferInboundSettings(raw string, nativeClients []model.Client) (string, error) {
	settings := make(map[string]any)
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &settings); err != nil || settings == nil {
			if err == nil {
				err = errors.New("settings must be a JSON object")
			}
			return "", err
		}
	}
	if nativeClients == nil {
		nativeClients = []model.Client{}
	}
	settings["clients"] = nativeClients
	encoded, err := json.Marshal(settings)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func inboundConfigToModel(config ResellerTransferInboundConfig) *model.Inbound {
	return &model.Inbound{
		Remark:            config.Remark,
		SubSortIndex:      config.SubSortIndex,
		Enable:            config.Enable,
		Total:             config.Total,
		ExpiryTime:        config.ExpiryTime,
		TrafficReset:      config.TrafficReset,
		Listen:            config.Listen,
		Port:              config.Port,
		Protocol:          config.Protocol,
		Settings:          config.Settings,
		StreamSettings:    config.StreamSettings,
		Tag:               config.Tag,
		Sniffing:          config.Sniffing,
		ShareAddrStrategy: config.ShareAddrStrategy,
		ShareAddr:         config.ShareAddr,
		OriginNodeGuid:    config.OriginNodeGuid,
	}
}

func inboundConfigReference(config ResellerTransferInboundConfig) ClientTransferInboundRef {
	return ClientTransferInboundRef{
		Tag:            config.Tag,
		Remark:         config.Remark,
		Protocol:       config.Protocol,
		Port:           config.Port,
		Listen:         config.Listen,
		OriginNodeGuid: config.OriginNodeGuid,
	}
}

func buildResellerTransferInboundDefinitions(inboundIDs []int, assignedInboundIDs []int, entries []ClientTransferEntry) ([]ResellerTransferInboundDefinition, []ClientTransferInboundRef, []ResellerTransferFallback, error) {
	db := database.GetDB()
	nativeByInbound := make(map[int][]model.Client)
	for _, entry := range entries {
		for _, ref := range entry.InboundRefs {
			if ref.ID <= 0 {
				return nil, nil, nil, fmt.Errorf("client %q contains an inbound without a source identity", entry.Client.Email)
			}
			copyClient := entry.Client
			if ref.FlowOverride != nil {
				copyClient.Flow = *ref.FlowOverride
			}
			nativeByInbound[ref.ID] = append(nativeByInbound[ref.ID], copyClient)
		}
	}

	definitions := make([]ResellerTransferInboundDefinition, 0, len(inboundIDs))
	refs := make([]ClientTransferInboundRef, 0, len(inboundIDs))
	refsByID := make(map[int]ClientTransferInboundRef, len(inboundIDs))
	owned := setForTransferInboundIDs(inboundIDs)
	assigned := setForTransferInboundIDs(assignedInboundIDs)
	seen := make(map[string]struct{}, len(inboundIDs))
	for _, id := range inboundIDs {
		var inbound model.Inbound
		if err := db.First(&inbound, id).Error; err != nil {
			return nil, nil, nil, err
		}
		ref, err := buildTransferInboundRef(db, id, "")
		if err != nil {
			return nil, nil, nil, err
		}
		ref.FlowOverride = nil
		ref.FallbackParent = nil
		if strings.TrimSpace(ref.Tag) == "" {
			return nil, nil, nil, fmt.Errorf("inbound %d has no portable tag", id)
		}
		key := transferInboundRefKey(ref)
		if _, duplicate := seen[key]; duplicate {
			return nil, nil, nil, fmt.Errorf("duplicate portable inbound identity %q", key)
		}
		seen[key] = struct{}{}

		var clients []model.Client
		if isNativeProtocol(inbound.Protocol) {
			clients = nativeByInbound[id]
			if len(clients) == 0 {
				return nil, nil, nil, fmt.Errorf("native inbound %q has no explicitly transferred clients", inbound.Tag)
			}
		}
		config, err := resellerTransferInboundConfigFromModel(&inbound, clients)
		if err != nil {
			return nil, nil, nil, err
		}
		_, assignedToReseller := assigned[id]
		definitions = append(definitions, ResellerTransferInboundDefinition{Ref: ref, Inbound: config, Assigned: assignedToReseller})
		refs = append(refs, ref)
		refsByID[id] = ref
	}

	var rows []model.InboundFallback
	if err := db.Where("master_id IN ?", inboundIDs).Order("master_id ASC, sort_order ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, nil, nil, err
	}
	fallbacks := make([]ResellerTransferFallback, 0, len(rows))
	for _, row := range rows {
		master, ok := refsByID[row.MasterId]
		if !ok {
			continue
		}
		fallback := ResellerTransferFallback{
			Master:    master,
			Name:      row.Name,
			Alpn:      row.Alpn,
			Path:      row.Path,
			Dest:      row.Dest,
			Xver:      row.Xver,
			SortOrder: row.SortOrder,
		}
		if row.ChildId > 0 {
			if _, assigned := owned[row.ChildId]; !assigned {
				// Never carry an unassigned child or its destination topology.
				continue
			}
			child := refsByID[row.ChildId]
			fallback.Child = &child
		} else if strings.TrimSpace(row.Dest) == "" {
			continue
		}
		fallbacks = append(fallbacks, fallback)
	}
	return definitions, refs, fallbacks, nil
}
func transferDefinitionKey(ref ClientTransferInboundRef) string {
	return transferInboundRefKey(ClientTransferInboundRef{
		Tag:            strings.TrimSpace(ref.Tag),
		Remark:         ref.Remark,
		Protocol:       ref.Protocol,
		Port:           ref.Port,
		Listen:         ref.Listen,
		OriginNodeGuid: ref.OriginNodeGuid,
	})
}

func refsSamePortableIdentity(a, b ClientTransferInboundRef) bool {
	return transferDefinitionKey(a) == transferDefinitionKey(b) &&
		strings.TrimSpace(a.Tag) != "" &&
		a.Remark == b.Remark && a.Protocol == b.Protocol && a.Port == b.Port &&
		a.Listen == b.Listen && a.OriginNodeGuid == b.OriginNodeGuid
}

func validateResellerTransferInboundDefinitions(envelope ResellerTransferEnvelope) error {
	if len(envelope.Inbounds) > maxResellerTransferInbounds || len(envelope.InboundDefinitions) > maxResellerTransferInbounds {
		return errors.New("reseller transfer contains too many inbounds")
	}
	if len(envelope.Inbounds) != len(envelope.InboundDefinitions) {
		return errors.New("reseller transfer inbound definitions do not match inbound assignments")
	}
	definitions := make(map[string]ResellerTransferInboundDefinition, len(envelope.InboundDefinitions))
	for index, definition := range envelope.InboundDefinitions {
		if strings.TrimSpace(definition.Ref.Tag) == "" {
			return fmt.Errorf("inbound definition %d has no portable tag", index)
		}
		if !refsSamePortableIdentity(definition.Ref, inboundConfigReference(definition.Inbound)) {
			return fmt.Errorf("inbound definition %q does not match its portable identity", definition.Ref.Tag)
		}
		key := transferDefinitionKey(definition.Ref)
		if _, exists := definitions[key]; exists {
			return fmt.Errorf("duplicate inbound definition %q", definition.Ref.Tag)
		}
		if _, err := resellerTransferInboundSettings(definition.Inbound.Settings, nil); err != nil {
			return fmt.Errorf("inbound definition %q has invalid settings: %w", definition.Ref.Tag, err)
		}
		if err := validateDefinitionClients(definition, envelope.Clients); err != nil {
			return err
		}
		definitions[key] = definition
	}
	for _, ref := range envelope.Inbounds {
		key := transferDefinitionKey(ref)
		definition, exists := definitions[key]
		if !exists || !refsSamePortableIdentity(ref, definition.Ref) {
			return fmt.Errorf("inbound assignment %q has no matching definition", ref.Tag)
		}
	}
	if err := validateResellerTransferPortableMembership(envelope); err != nil {
		return err
	}
	return validateResellerTransferFallbacks(envelope)
}

func validateDefinitionClients(definition ResellerTransferInboundDefinition, entries []ClientTransferEntry) error {
	var settings map[string]any
	if err := json.Unmarshal([]byte(definition.Inbound.Settings), &settings); err != nil || settings == nil {
		if err == nil {
			err = errors.New("settings must be a JSON object")
		}
		return fmt.Errorf("inbound definition %q has invalid settings: %w", definition.Ref.Tag, err)
	}
	clients, _ := settings["clients"].([]any)
	if !isNativeProtocol(definition.Inbound.Protocol) {
		if len(clients) != 0 {
			return fmt.Errorf("inbound definition %q contains client credentials", definition.Ref.Tag)
		}
		return nil
	}
	if len(clients) == 0 {
		return fmt.Errorf("native inbound definition %q has no transferred clients", definition.Ref.Tag)
	}
	allowed := make(map[string]struct{})
	for _, entry := range entries {
		for _, ref := range entry.InboundRefs {
			if refsSamePortableIdentity(ref, definition.Ref) {
				allowed[transferEmailKey(entry.Client.Email)] = struct{}{}
			}
		}
	}
	seen := make(map[string]struct{}, len(clients))
	for _, raw := range clients {
		encoded, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var client model.Client
		if err := json.Unmarshal(encoded, &client); err != nil {
			return fmt.Errorf("native inbound definition %q has invalid client: %w", definition.Ref.Tag, err)
		}
		key := transferEmailKey(client.Email)
		if _, ok := allowed[key]; !ok || key == "" {
			return fmt.Errorf("native inbound definition %q includes a client outside this reseller transfer", definition.Ref.Tag)
		}
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("native inbound definition %q repeats client %q", definition.Ref.Tag, client.Email)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validateResellerTransferPortableMembership(envelope ResellerTransferEnvelope) error {
	allowed := make(map[string]struct{}, len(envelope.Inbounds))
	for _, ref := range envelope.Inbounds {
		allowed[transferDefinitionKey(ref)] = struct{}{}
	}
	for index, entry := range envelope.Clients {
		if len(entry.InboundRefs) == 0 {
			return fmt.Errorf("client entry %d has no portable inbound attachments", index)
		}
		for _, ref := range entry.InboundRefs {
			if _, ok := allowed[transferDefinitionKey(ref)]; !ok {
				return fmt.Errorf("client %q attaches to an inbound outside this reseller transfer", entry.Client.Email)
			}
		}
	}
	return nil
}

func validateResellerTransferFallbacks(envelope ResellerTransferEnvelope) error {
	allowed := make(map[string]struct{}, len(envelope.Inbounds))
	for _, ref := range envelope.Inbounds {
		allowed[transferDefinitionKey(ref)] = struct{}{}
	}
	seen := make(map[string]struct{}, len(envelope.Fallbacks))
	for index, fallback := range envelope.Fallbacks {
		masterKey := transferDefinitionKey(fallback.Master)
		if _, ok := allowed[masterKey]; !ok || strings.TrimSpace(fallback.Master.Tag) == "" {
			return fmt.Errorf("fallback %d master is outside this reseller transfer", index)
		}
		childKey := ""
		if fallback.Child != nil {
			childKey = transferDefinitionKey(*fallback.Child)
			if _, ok := allowed[childKey]; !ok || strings.TrimSpace(fallback.Child.Tag) == "" {
				return fmt.Errorf("fallback %d child is outside this reseller transfer", index)
			}
		} else if strings.TrimSpace(fallback.Dest) == "" {
			return fmt.Errorf("fallback %d has neither a transferred child nor a destination", index)
		}
		key := strings.Join([]string{masterKey, childKey, fallback.Path, fallback.Dest, fallback.Name, fallback.Alpn, fmt.Sprint(fallback.Xver), fmt.Sprint(fallback.SortOrder)}, "|")
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("duplicate fallback %d", index)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func comparableResellerTransferInboundConfig(config ResellerTransferInboundConfig) (ResellerTransferInboundConfig, error) {
	settings, err := resellerTransferInboundSettings(config.Settings, nil)
	if err != nil {
		return ResellerTransferInboundConfig{}, err
	}
	config.Settings = settings
	return config, nil
}

func destinationInboundMatchesDefinition(inbound model.Inbound, definition ResellerTransferInboundDefinition) (bool, error) {
	config, err := resellerTransferInboundConfigFromModel(&inbound, nil)
	if err != nil {
		return false, err
	}
	left, err := comparableResellerTransferInboundConfig(config)
	if err != nil {
		return false, err
	}
	right, err := comparableResellerTransferInboundConfig(definition.Inbound)
	if err != nil {
		return false, err
	}
	return reflect.DeepEqual(left, right), nil
}

func preflightResellerTransferInboundDefinitions(envelope ResellerTransferEnvelope) (map[string]int, error) {
	var destination []model.Inbound
	if err := database.GetDB().Find(&destination).Error; err != nil {
		return nil, err
	}
	resolved := make(map[string]int, len(envelope.InboundDefinitions))
	for _, definition := range envelope.InboundDefinitions {
		id, err := resolveTransferIdentity(definition.Ref, destination)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			// Tags are globally unique. A same-tag listener with any different
			// portable property is an explicit conflict, never an invitation to
			// overwrite or duplicate that local inbound.
			for _, inbound := range destination {
				if inbound.Tag == definition.Ref.Tag {
					return nil, fmt.Errorf("destination inbound tag %q conflicts with this transfer", definition.Ref.Tag)
				}
			}
			continue
		}
		var inbound model.Inbound
		for _, candidate := range destination {
			if candidate.Id == id {
				inbound = candidate
				break
			}
		}
		matches, err := destinationInboundMatchesDefinition(inbound, definition)
		if err != nil {
			return nil, err
		}
		if !matches {
			return nil, fmt.Errorf("destination inbound %q conflicts with this transfer's configuration", definition.Ref.Tag)
		}
		resolved[transferDefinitionKey(definition.Ref)] = id
	}
	return resolved, nil
}

func resolveImportedResellerTransferInbounds(envelope ResellerTransferEnvelope) ([]int, error) {
	return resolveResellerTransferInbounds(envelope.Inbounds)
}

func resellerTransferAssignedInboundIDs(envelope ResellerTransferEnvelope, resolved []int) ([]int, error) {
	if len(envelope.Inbounds) != len(resolved) {
		return nil, errors.New("reseller transfer inbound resolution is incomplete")
	}
	byRef := make(map[string]int, len(resolved))
	for index, ref := range envelope.Inbounds {
		byRef[transferDefinitionKey(ref)] = resolved[index]
	}
	assigned := make([]int, 0, len(envelope.InboundDefinitions))
	for _, definition := range envelope.InboundDefinitions {
		if !definition.Assigned {
			continue
		}
		id, ok := byRef[transferDefinitionKey(definition.Ref)]
		if !ok {
			return nil, fmt.Errorf("assigned inbound %q was not resolved", definition.Ref.Tag)
		}
		assigned = append(assigned, id)
	}
	return transferUniqueInts(assigned), nil
}

func resolveImportedFallbackRef(ref ClientTransferInboundRef) (int, error) {
	ids, _, err := resolveTransferEntry(ClientTransferEntry{InboundRefs: []ClientTransferInboundRef{ref}})
	if err != nil {
		return 0, err
	}
	if len(ids) != 1 {
		return 0, fmt.Errorf("fallback inbound %q was not found", ref.Tag)
	}
	return ids[0], nil
}

func fallbackMatchesTransfer(row model.InboundFallback, wanted model.InboundFallback) bool {
	return row.MasterId == wanted.MasterId && row.ChildId == wanted.ChildId &&
		row.Name == wanted.Name && row.Alpn == wanted.Alpn && row.Path == wanted.Path &&
		row.Dest == wanted.Dest && row.Xver == wanted.Xver && row.SortOrder == wanted.SortOrder
}

func restoreResellerTransferFallbacks(envelope ResellerTransferEnvelope, result *resellerTransferInboundImportResult) error {
	if result == nil || len(envelope.Fallbacks) == 0 {
		return nil
	}
	created := make(map[int]struct{}, len(result.createdID))
	for _, id := range result.createdID {
		created[id] = struct{}{}
	}
	db := database.GetDB()
	for _, fallback := range envelope.Fallbacks {
		masterID, err := resolveImportedFallbackRef(fallback.Master)
		if err != nil {
			return err
		}
		childID := 0
		if fallback.Child != nil {
			childID, err = resolveImportedFallbackRef(*fallback.Child)
			if err != nil {
				return err
			}
		}
		wanted := model.InboundFallback{
			MasterId:  masterID,
			ChildId:   childID,
			Name:      fallback.Name,
			Alpn:      fallback.Alpn,
			Path:      fallback.Path,
			Dest:      fallback.Dest,
			Xver:      fallback.Xver,
			SortOrder: fallback.SortOrder,
		}
		var rows []model.InboundFallback
		if err := db.Where("master_id = ?", masterID).Find(&rows).Error; err != nil {
			return err
		}
		matched := false
		for _, row := range rows {
			if fallbackMatchesTransfer(row, wanted) {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		// A fallback changes the master's runtime behavior. Never add it to an
		// existing matching listener: that could capture an unrelated local
		// deployment. It may be created only with the fresh listener(s) made by
		// this transfer; an exact existing fallback is safely idempotent above.
		if _, masterCreated := created[masterID]; !masterCreated {
			return fmt.Errorf("destination fallback master %q conflicts with this transfer", fallback.Master.Tag)
		}
		if childID > 0 {
			if _, childCreated := created[childID]; !childCreated {
				return fmt.Errorf("destination fallback child %q conflicts with this transfer", fallback.Child.Tag)
			}
		}
		if err := db.Create(&wanted).Error; err != nil {
			return err
		}
		result.createdFallbackIDs = append(result.createdFallbackIDs, wanted.Id)
		result.restart = true
	}
	return nil
}

func rollbackCreatedResellerTransferInbounds(inboundSvc *InboundService, result *resellerTransferInboundImportResult) error {
	if result == nil {
		return nil
	}
	var failures []error
	if len(result.createdFallbackIDs) > 0 {
		if err := database.GetDB().Where("id IN ?", result.createdFallbackIDs).Delete(&model.InboundFallback{}).Error; err != nil {
			failures = append(failures, fmt.Errorf("remove imported fallbacks: %w", err))
		}
	}
	for index := len(result.createdID) - 1; index >= 0; index-- {
		if _, err := inboundSvc.DelInbound(result.createdID[index]); err != nil {
			failures = append(failures, fmt.Errorf("remove imported inbound %d: %w", result.createdID[index], err))
		}
	}
	return errors.Join(failures...)
}

// restoreResellerTransferInboundDefinitions creates only definitions that do
// not already have an identical portable counterpart. Existing matching
// listeners are never modified. All deterministic matching and configuration
// checks have completed before the first create; a later creation failure
// compensates every listener created by this transfer.
func restoreResellerTransferInboundDefinitions(inboundSvc *InboundService, ownerID int, envelope ResellerTransferEnvelope) (*resellerTransferInboundImportResult, error) {
	if ownerID <= 0 {
		return nil, errors.New("destination inbound owner is required")
	}
	resolved, err := preflightResellerTransferInboundDefinitions(envelope)
	if err != nil {
		return nil, err
	}
	result := &resellerTransferInboundImportResult{}
	for _, definition := range envelope.InboundDefinitions {
		key := transferDefinitionKey(definition.Ref)
		if existingID, exists := resolved[key]; exists {
			result.reused++
			// V2 accidentally created listeners with UserId zero. A zero owner
			// cannot see any inbound in the panel UI, so an exact identity/config
			// re-import is the narrowly scoped repair path. Do not take over a
			// listener already owned by another destination user.
			updated := database.GetDB().Model(&model.Inbound{}).
				Where("id = ? AND user_id = ?", existingID, 0).
				Update("user_id", ownerID)
			if updated.Error != nil {
				return nil, updated.Error
			}
			if updated.RowsAffected > 0 {
				result.repairedOwner++
			}
			continue
		}
		inbound := inboundConfigToModel(definition.Inbound)
		// User IDs are local authorization identities, never portable data. A
		// missing owner makes an imported listener invisible to every panel UI
		// query (which filters by user_id), so bind it explicitly to the admin
		// performing this import.
		inbound.UserId = ownerID
		created, restart, createErr := inboundSvc.AddInboundPreservingExistingClients(inbound)
		if createErr != nil {
			if rollbackErr := rollbackCreatedResellerTransferInbounds(inboundSvc, result); rollbackErr != nil {
				createErr = fmt.Errorf("%w (rollback: %v)", createErr, rollbackErr)
			}
			return nil, createErr
		}
		result.created++
		result.createdID = append(result.createdID, created.Id)
		result.restart = result.restart || restart
	}
	if err := restoreResellerTransferFallbacks(envelope, result); err != nil {
		if rollbackErr := rollbackCreatedResellerTransferInbounds(inboundSvc, result); rollbackErr != nil {
			err = fmt.Errorf("%w (rollback: %v)", err, rollbackErr)
		}
		return nil, err
	}
	ids, err := resolveImportedResellerTransferInbounds(envelope)
	if err != nil {
		if rollbackErr := rollbackCreatedResellerTransferInbounds(inboundSvc, result); rollbackErr != nil {
			err = fmt.Errorf("%w (rollback: %v)", err, rollbackErr)
		}
		return nil, err
	}
	result.ids = ids
	return result, nil
}
