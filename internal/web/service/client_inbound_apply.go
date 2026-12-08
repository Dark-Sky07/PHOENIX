package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/pppvpn"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/random"
	"github.com/Dark-Sky07/phoenix/internal/web/runtime"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"gorm.io/gorm"
)

// clientsFromSettings returns the raw clients array of an inbound settings
// map. Daemon-served inbounds (openvpn) carry no Xray-style clients array
// until the first client attaches, so a missing or mistyped "clients" key
// normalizes to an empty slice instead of panicking the type assertion.
func clientsFromSettings(settings map[string]any) []any {
	if clients, ok := settings["clients"].([]any); ok {
		return clients
	}
	return []any{}
}

// reconcilePPPVPNRuntime makes client attach/update/delete operations visible to
// the host daemon before the periodic job runs. It is intentionally a no-op
// for every other protocol so the existing Xray runtime path is unchanged.
func reconcilePPPVPNRuntime(inbound *model.Inbound) error {
	if inbound == nil || inbound.NodeID != nil {
		return nil
	}
	if isNativeProtocol(inbound.Protocol) {
		before := inbound.Settings
		if err := normalizeNativeInboundSettings(inbound); err != nil {
			return fmt.Errorf("normalize native sidecar settings: %w", err)
		}
		if inbound.Settings != before {
			if err := database.GetDB().Model(&model.Inbound{}).Where("id = ?", inbound.Id).Update("settings", inbound.Settings).Error; err != nil {
				return err
			}
		}
		return nil
	}
	if inbound.Enable && (inbound.Protocol == model.L2TP || inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP) {
		// The settings array can still contain quota-disabled credentials.
		// Never install it raw when the authoritative traffic filter fails.
		filtered, err := (&InboundService{}).buildRuntimeInboundForAPI(database.GetDB(), inbound)
		if err != nil {
			return fmt.Errorf("build filtered PPP VPN runtime settings: %w", err)
		}
		inbound = filtered
	}
	if inbound.Protocol == model.L2TP {
		if !inbound.Enable {
			return l2tp.GetManager().RemoveChecked(inbound.Id)
		}
		instance, ok := l2tp.InstanceFromInbound(inbound, nil)
		if !ok {
			return common.NewError("invalid l2tp settings or credentials")
		}
		instance.XrayRelayPort = (&XrayService{}).DaemonRelayPort(inbound.Tag)
		return l2tp.GetManager().Ensure(instance)
	}
	if inbound.Protocol == model.SSTP || inbound.Protocol == model.PPTP {
		if !inbound.Enable {
			return pppvpn.GetManager().RemoveChecked(inbound.Id)
		}
		instance, ok := pppvpn.InstanceFromInbound(inbound, nil)
		if !ok {
			return common.NewErrorf("invalid %s settings or credentials", inbound.Protocol)
		}
		instance.XrayRelayPort = (&XrayService{}).DaemonRelayPort(inbound.Tag)
		return pppvpn.GetManager().Ensure(instance)
	}
	return nil
}

// delInboundClients removes several clients from a single inbound in one pass:
// one settings rewrite, one runtime sweep, one Save and one SyncInbound for the
// whole batch, instead of repeating the full per-client cycle. It mirrors the
// semantics of DelInboundClientByEmail for each removed client. needRestart is
// the OR across all removals.
func (s *ClientService) delInboundClients(inboundSvc *InboundService, inboundId int, recs []*model.ClientRecord, keepTraffic bool) (needRestart bool, err error) {
	if len(recs) == 0 {
		return false, nil
	}
	defer lockInbound(inboundId).Unlock()

	oldInbound, err := inboundSvc.GetInbound(inboundId)
	if err != nil {
		logger.Error("Load Old Data Error")
		return false, err
	}

	var settings map[string]any
	if err := json.Unmarshal([]byte(oldInbound.Settings), &settings); err != nil {
		return false, err
	}

	// Match by email — the client's stable identity (see Delete). Removes every
	// entry carrying a wanted email, independent of credential drift.
	wanted := make(map[string]struct{}, len(recs))
	for _, rec := range recs {
		if key := transferEmailKey(rec.Email); key != "" {
			wanted[key] = struct{}{}
		}
	}

	// Daemon-served settings (openvpn) may lack the clients array entirely —
	// that just means there is nothing to remove here.
	interfaceClients := clientsFromSettings(settings)

	type removedClient struct {
		email      string
		needApiDel bool
	}
	removed := make([]removedClient, 0, len(wanted))
	newClients := make([]any, 0, len(interfaceClients))
	for _, client := range interfaceClients {
		c, ok := client.(map[string]any)
		if !ok {
			newClients = append(newClients, client)
			continue
		}
		email, _ := c["email"].(string)
		if _, hit := wanted[transferEmailKey(email)]; hit && transferEmailKey(email) != "" {
			enable, _ := c["enable"].(bool)
			removed = append(removed, removedClient{email: email, needApiDel: enable})
			continue
		}
		newClients = append(newClients, client)
	}

	if len(removed) == 0 {
		// The canonical link can outlive a missing/lagging settings.clients
		// entry. This client is already absent from the daemon payload, so an
		// explicit detach must still remove only that stale association while
		// retaining the client record and all traffic evidence.
		ids := make([]int, 0, len(recs))
		for _, rec := range recs {
			if rec != nil && rec.Id > 0 {
				ids = append(ids, rec.Id)
			}
		}
		if len(ids) > 0 {
			if err := database.GetDB().Where("inbound_id = ? AND client_id IN ?", inboundId, ids).Delete(&model.ClientInbound{}).Error; err != nil {
				return false, err
			}
		}
		return false, nil
	}

	removedEmailsForGuard := make([]string, 0, len(removed))
	for _, r := range removed {
		removedEmailsForGuard = append(removedEmailsForGuard, r.email)
	}
	// A detach retains ClientTraffic and the canonical client record, so it is
	// safe to remove the association even when a local daemon's final session
	// accounting cannot be proven. Calls that discard traffic or the identity
	// keep the stricter removal fence.
	if !keepTraffic {
		if err := rejectUnprovenDaemonRemoval(database.GetDB(), removedEmailsForGuard, []int{inboundId}); err != nil {
			return false, err
		}
	}

	db := database.GetDB()
	newClients = compactOrphans(db, newClients)
	if newClients == nil {
		newClients = []any{}
	}
	settings["clients"] = newClients
	newSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	oldInbound.Settings = string(newSettings)
	if isNativeProtocol(oldInbound.Protocol) {
		// A native sidecar inbound must always retain at least one enabled
		// credential. Validate a copy before deleting accounting state; SyncInbound
		// will canonicalize the persisted row after it has rebuilt client links.
		candidate := *oldInbound
		if err := normalizeNativeInboundSettings(&candidate); err != nil {
			return false, err
		}
	}

	var sharedSet map[string]bool
	if !keepTraffic {
		removedEmails := make([]string, 0, len(removed))
		for _, r := range removed {
			if r.email != "" {
				removedEmails = append(removedEmails, r.email)
			}
		}
		var sharedErr error
		sharedSet, sharedErr = inboundSvc.emailsUsedByOtherInbounds(removedEmails, inboundId)
		if sharedErr != nil {
			return false, sharedErr
		}
	}

	markDirty := false
	localRemovalAttempted := false
	remoteRemovalAttempted := false
	defer func() {
		// Runtime calls cannot be rolled back if a later save or sync fails.
		// Also preserve a dirty plan across any subsequent early return.
		if oldInbound.NodeID != nil && (markDirty || (err != nil && remoteRemovalAttempted)) {
			if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty after client detach:", dErr)
			}
		}
	}()
	for _, r := range removed {
		email := r.email
		emailShared := sharedSet[strings.ToLower(strings.TrimSpace(email))]
		if !emailShared && !keepTraffic {
			if err := inboundSvc.DelClientIPs(db, email); err != nil {
				logger.Error("Error in delete client IPs")
				return needRestart || localRemovalAttempted, err
			}
		}
		if len(email) > 0 {
			if !emailShared && !keepTraffic {
				if err := inboundSvc.DelClientStat(db, email); err != nil {
					logger.Error("Delete stats Data Error")
					return needRestart || localRemovalAttempted, err
				}
			}
			if r.needApiDel && oldInbound.NodeID == nil && !isNativeProtocol(oldInbound.Protocol) {
				localRemovalAttempted = true
				rt, rterr := inboundSvc.runtimeFor(oldInbound)
				if rterr != nil {
					needRestart = true
				} else if err1 := rt.RemoveUser(context.Background(), oldInbound, email); err1 != nil {
					needRestart = true
				}
			}
		}
		if oldInbound.NodeID != nil && len(email) > 0 && !isNativeProtocol(oldInbound.Protocol) {
			rt, push, dirty, perr := inboundSvc.nodePushPlan(oldInbound)
			if perr != nil {
				return needRestart || localRemovalAttempted, perr
			}
			if dirty {
				markDirty = true
			}
			if push {
				remoteRemovalAttempted = true
				if err1 := rt.DeleteUser(context.Background(), oldInbound, email); err1 != nil {
					logger.Warning("Error in deleting client on", rt.Name(), ":", err1)
					markDirty = true
				}
			}
		}
	}

	if err := db.Save(oldInbound).Error; err != nil {
		return needRestart || localRemovalAttempted, err
	}
	if err := reconcilePPPVPNRuntime(oldInbound); err != nil {
		logger.Warning("PPP VPN: synchronous client removal reconcile failed:", err)
		needRestart = true
	}
	finalClients, gcErr := inboundSvc.GetClients(oldInbound)
	if gcErr != nil {
		return needRestart || localRemovalAttempted, gcErr
	}
	if err := s.SyncInbound(db, inboundId, finalClients); err != nil {
		return needRestart || localRemovalAttempted, err
	}
	if oldInbound.NodeID == nil {
		switch oldInbound.Protocol {
		case model.AmneziaWG:
			if inboundSvc.applyLocalAmneziaWG(oldInbound.Id) != nil {
				needRestart = true
			}
		case model.TUIC:
			if inboundSvc.applyLocalTuic(oldInbound.Id) != nil {
				needRestart = true
			}
		}
	}
	return needRestart, nil
}

// otherTunnelAllowedIPs maps every AllowedIPs entry claimed on another
// WireGuard/AmneziaWG inbound to a description of which one holds it: the
// per-inbound defaulters only check their own client list, so two inbounds
// sharing a subnet could otherwise hand out the same address. Disabled
// siblings count too, keeping their addresses reserved for a later re-enable.
//
// selfEmails skips this identity's own entries. Email is globally unique, so a
// match there is never a real collision -- and Attach deliberately reuses one
// address across every inbound it attaches the identity to.
func (s *ClientService) otherTunnelAllowedIPs(db *gorm.DB, inboundSvc *InboundService, excludeID int, selfEmails map[string]struct{}) (map[string]string, error) {
	var inbounds []*model.Inbound
	err := db.Model(model.Inbound{}).
		Where("protocol IN ? AND id != ?", []model.Protocol{model.WireGuard, model.AmneziaWG}, excludeID).
		Find(&inbounds).Error
	if err != nil {
		return nil, err
	}
	used := make(map[string]string)
	for _, ib := range inbounds {
		clients, cErr := inboundSvc.GetClients(ib)
		if cErr != nil {
			continue
		}
		name := ib.Remark
		if name == "" {
			name = ib.Tag
		}
		label := fmt.Sprintf("inbound '%s' (#%d)", name, ib.Id)
		for _, c := range clients {
			if _, self := selfEmails[strings.ToLower(c.Email)]; self {
				continue
			}
			for _, addr := range c.AllowedIPs {
				used[addr] = label
			}
		}
	}
	return used, nil
}

func (s *ClientService) checkEmailsExistForClients(inboundSvc *InboundService, clients []model.Client, emailSubIDs map[string]string) (string, error) {
	if emailSubIDs == nil {
		var err error
		emailSubIDs, err = inboundSvc.getAllEmailSubIDs()
		if err != nil {
			return "", err
		}
	}
	seen := make(map[string]string, len(clients))
	for _, client := range clients {
		if client.Email == "" {
			continue
		}
		key := strings.ToLower(client.Email)
		if prev, ok := seen[key]; ok {
			if prev != client.SubID || client.SubID == "" {
				return client.Email, nil
			}
			continue
		}
		seen[key] = client.SubID
		if existingSub, ok := emailSubIDs[key]; ok {
			if client.SubID == "" || existingSub == "" || existingSub != client.SubID {
				return client.Email, nil
			}
		}
	}
	return "", nil
}

func (s *ClientService) AddInboundClient(inboundSvc *InboundService, data *model.Inbound) (bool, error) {
	return s.addInboundClient(inboundSvc, data, nil)
}

// addInboundClient is AddInboundClient with an optional precomputed email→subId
// map. Bulk callers pass a single snapshot so the global getAllEmailSubIDs scan
// runs once for the whole batch instead of once per target inbound; a nil map
// makes it compute its own (the single-add path).
func (s *ClientService) addInboundClient(inboundSvc *InboundService, data *model.Inbound, emailSubIDs map[string]string) (needRestart bool, err error) {
	defer lockInbound(data.Id).Unlock()
	if data.Protocol == model.WireGuard || data.Protocol == model.AmneziaWG {
		tunnelAddressMutationMu.Lock()
		defer tunnelAddressMutationMu.Unlock()
	}

	clients, err := inboundSvc.GetClients(data)
	if err != nil {
		return false, err
	}

	var settings map[string]any
	err = json.Unmarshal([]byte(data.Settings), &settings)
	if err != nil {
		return false, err
	}

	interfaceClients := clientsFromSettings(settings)
	nowTs := time.Now().Unix() * 1000
	for i := range interfaceClients {
		if cm, ok := interfaceClients[i].(map[string]any); ok {
			if _, ok2 := cm["created_at"]; !ok2 {
				cm["created_at"] = nowTs
			}
			cm["updated_at"] = nowTs
			existingSub, _ := cm["subId"].(string)
			if strings.TrimSpace(existingSub) == "" {
				cm["subId"] = random.NumLower(16)
			}
			interfaceClients[i] = cm
		}
	}
	existEmail, err := s.checkEmailsExistForClients(inboundSvc, clients, emailSubIDs)
	if err != nil {
		return false, err
	}
	if existEmail != "" {
		return false, common.NewError("Duplicate email:", existEmail)
	}

	oldInbound, err := inboundSvc.GetInbound(data.Id)
	if err != nil {
		return false, err
	}
	existingClients, err := inboundSvc.GetClients(oldInbound)
	if err != nil {
		return false, err
	}

	var selfEmails map[string]struct{}
	if oldInbound.Protocol == model.WireGuard || oldInbound.Protocol == model.AmneziaWG {
		selfEmails = make(map[string]struct{}, len(clients))
		for _, c := range clients {
			if c.Email != "" {
				selfEmails[strings.ToLower(c.Email)] = struct{}{}
			}
		}
		crossUsed, cErr := s.otherTunnelAllowedIPs(database.GetDB(), inboundSvc, oldInbound.Id, selfEmails)
		if cErr != nil {
			return false, cErr
		}
		if oldInbound.Protocol == model.WireGuard {
			if dErr := defaultWireguardClients(oldInbound.Settings, existingClients, clients, interfaceClients, crossUsed); dErr != nil {
				return false, dErr
			}
		} else if dErr := defaultAmneziaWGClients(oldInbound.Settings, existingClients, clients, interfaceClients, crossUsed); dErr != nil {
			return false, dErr
		}
	}
	if oldInbound.Protocol == model.L2TP {
		if err := validateL2TPClientCredentials(clients); err != nil {
			return false, err
		}
	}
	if oldInbound.Protocol == model.SSTP || oldInbound.Protocol == model.PPTP {
		if err := validatePPPVPNClientCredentials(oldInbound.Protocol, clients); err != nil {
			return false, err
		}
	}

	for _, client := range clients {
		if strings.TrimSpace(client.Email) == "" {
			return false, common.NewError("client email is required")
		}
		switch oldInbound.Protocol {
		case model.OpenVPN, model.L2TP, model.SSTP, model.PPTP:
			// Daemon identity is the email. PPP VPNs authenticate with the
			// Client.Password field.
			if oldInbound.Protocol == model.L2TP && client.Password == "" {
				return false, common.NewError("l2tp client password is required")
			}
		case "trojan", "masque":
			if client.Password == "" {
				return false, common.NewError("empty client ID")
			}
		case "shadowsocks":
			if client.Email == "" {
				return false, common.NewError("empty client ID")
			}
		case "hysteria":
			if client.Auth == "" {
				return false, common.NewError("empty client ID")
			}
		case "wireguard", "amneziawg":
			if client.PublicKey == "" {
				return false, common.NewError("wireguard client requires a key")
			}
		case model.AnyTLS, model.Naive, model.ShadowTLS:
			if client.Password == "" {
				return false, common.NewErrorf("%s client password is required", oldInbound.Protocol)
			}
		case "tuic":
			if client.ID == "" {
				return false, common.NewError("empty client ID")
			}
			if client.Password == "" {
				return false, common.NewError("tuic client requires a password")
			}
			if client.Email == "" {
				return false, common.NewError("empty client email")
			}
		default:
			if client.ID == "" {
				return false, common.NewError("empty client ID")
			}
		}
	}

	var oldSettings map[string]any
	err = json.Unmarshal([]byte(oldInbound.Settings), &oldSettings)
	if err != nil {
		return false, err
	}

	if oldInbound.Protocol == model.Shadowsocks {
		applyShadowsocksClientMethod(interfaceClients, oldSettings)
	}

	// The target settings may have no clients array yet (openvpn attach) —
	// normalize to empty so the append seeds it.
	oldClients := clientsFromSettings(oldSettings)
	oldClients = compactOrphans(database.GetDB(), oldClients)
	oldClients = append(oldClients, interfaceClients...)

	oldSettings["clients"] = oldClients

	newSettings, err := json.MarshalIndent(oldSettings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)

	db := database.GetDB()
	tx := db.Begin()
	if tx.Error != nil {
		return false, tx.Error
	}

	markDirty := false
	remoteRuntimeAttempted := false
	markRemoteDirty := func() {
		if oldInbound.NodeID != nil {
			if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty after client add:", dErr)
			}
		}
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			tx.Rollback()
			if remoteRuntimeAttempted {
				markRemoteDirty()
			}
			panic(recovered)
		}
		if err != nil {
			needRestart = true // runtime may have been touched before rollback
			tx.Rollback()
			if remoteRuntimeAttempted {
				markRemoteDirty()
			}
			return
		}
		if commitErr := tx.Commit().Error; commitErr != nil {
			err = fmt.Errorf("commit inbound client add: %w", commitErr)
			needRestart = true
			if remoteRuntimeAttempted {
				markRemoteDirty()
			}
			return
		}
		if oldInbound.NodeID == nil {
			if pppErr := reconcilePPPVPNRuntime(oldInbound); pppErr != nil {
				logger.Warning("PPP VPN: synchronous client reconcile failed:", pppErr)
				needRestart = true
			}
			switch oldInbound.Protocol {
			case model.TUIC:
				if inboundSvc.applyLocalTuic(oldInbound.Id) != nil {
					needRestart = true
				}
			case model.AmneziaWG:
				if inboundSvc.applyLocalAmneziaWG(oldInbound.Id) != nil {
					needRestart = true
				}
			}
		}
		if markDirty {
			markRemoteDirty()
		}
	}()

	needRestart = false
	var rt runtime.Runtime
	push := false
	if !isNativeProtocol(oldInbound.Protocol) {
		var dirty bool
		var perr error
		rt, push, dirty, perr = inboundSvc.nodePushPlan(oldInbound)
		if perr != nil {
			err = perr
			return false, err
		}
		if dirty {
			markDirty = true
		}
	}
	if oldInbound.NodeID == nil {
		for _, client := range clients {
			if len(client.Email) > 0 {
				if err = inboundSvc.AddClientStat(tx, data.Id, &client); err != nil {
					return false, err
				}
			}
		}
		if !isNativeProtocol(oldInbound.Protocol) {
			if !push {
				needRestart = true
			} else if oldInbound.Protocol == model.TUIC {
				// TUIC is reconciled via applyLocalTuic after commit.
			} else {
				for _, client := range clients {
					if len(client.Email) == 0 {
						needRestart = true
						continue
					}
					if !client.Enable {
						continue
					}
					cipher := ""
					if oldInbound.Protocol == "shadowsocks" {
						cipher = oldSettings["method"].(string)
					}
					err1 := rt.AddUser(context.Background(), oldInbound, map[string]any{
						"email":    client.Email,
						"id":       client.ID,
						"auth":     client.Auth,
						"security": client.Security,
						"flow":     client.Flow,
						"password": client.Password,
						"cipher":   cipher,
					})
					if err1 == nil {
						logger.Debug("Client added on", rt.Name(), ":", client.Email)
					} else {
						logger.Debug("Error in adding client on", rt.Name(), ":", err1)
						needRestart = true
					}
				}
			}
		}
	} else {
		for _, client := range clients {
			if len(client.Email) > 0 {
				if err = inboundSvc.AddClientStat(tx, data.Id, &client); err != nil {
					return false, err
				}
			}
			if !isNativeProtocol(oldInbound.Protocol) && push {
				remoteRuntimeAttempted = true
				if err1 := rt.AddClient(context.Background(), oldInbound, client); err1 != nil {
					logger.Warning("Error in adding client on", rt.Name(), ":", err1)
					markDirty = true
					push = false
				}
			}
		}
	}

	if err = tx.Save(oldInbound).Error; err != nil {
		return false, err
	}
	finalClients, gcErr := inboundSvc.GetClients(oldInbound)
	if gcErr != nil {
		err = gcErr
		return false, err
	}
	if err = s.SyncInbound(tx, oldInbound.Id, finalClients); err != nil {
		return false, err
	}
	return needRestart, nil
}

func (s *ClientService) UpdateInboundClient(inboundSvc *InboundService, data *model.Inbound, oldEmail string) (needRestart bool, err error) {
	defer lockInbound(data.Id).Unlock()

	clients, err := inboundSvc.GetClients(data)
	if err != nil {
		return false, err
	}
	if len(clients) == 0 {
		return false, common.NewError("client email is required")
	}

	var settings map[string]any
	err = json.Unmarshal([]byte(data.Settings), &settings)
	if err != nil {
		return false, err
	}

	interfaceClients := clientsFromSettings(settings)

	oldInbound, err := inboundSvc.GetInbound(data.Id)
	if err != nil {
		return false, err
	}
	if oldInbound.Protocol == model.L2TP {
		if err := validateL2TPClientCredentials(clients); err != nil {
			return false, err
		}
	}
	if oldInbound.Protocol == model.SSTP || oldInbound.Protocol == model.PPTP {
		if err := validatePPPVPNClientCredentials(oldInbound.Protocol, clients); err != nil {
			return false, err
		}
	}

	oldClients, err := inboundSvc.GetClients(oldInbound)
	if err != nil {
		return false, err
	}

	newClientId := ""
	switch oldInbound.Protocol {
	case model.OpenVPN, model.L2TP, model.SSTP, model.PPTP:
		// Daemon identity is the email; PPP VPNs use Password to authenticate.
		if oldInbound.Protocol == model.L2TP && clients[0].Password == "" {
			return false, common.NewError("l2tp client password is required")
		}
		newClientId = clients[0].Email
	case "trojan", "masque":
		newClientId = clients[0].Password
	case "shadowsocks":
		newClientId = clients[0].Email
	case "hysteria":
		newClientId = clients[0].Auth
	case "wireguard", "amneziawg":
		newClientId = clients[0].Email
	case model.AnyTLS, model.Naive, model.ShadowTLS:
		if clients[0].Password == "" {
			return false, common.NewErrorf("%s client password is required", oldInbound.Protocol)
		}
		newClientId = clients[0].Email
	case "tuic":
		if clients[0].Password == "" {
			return false, common.NewError("tuic client requires a password")
		}
		newClientId = clients[0].ID
	default:
		newClientId = clients[0].ID
	}

	// Locate the client to replace by email — the client's stable identity.
	// Credentials (uuid/password/auth) can drift from the inbound JSON, so they
	// are never used for matching.
	clientIndex := -1
	for index, oldClient := range oldClients {
		if strings.EqualFold(oldClient.Email, oldEmail) {
			oldEmail = oldClient.Email
			clientIndex = index
			break
		}
	}

	if newClientId == "" || clientIndex == -1 {
		return false, common.NewError("empty client ID")
	}
	if strings.TrimSpace(clients[0].Email) == "" {
		return false, common.NewError("client email is required")
	}

	if clients[0].Email != oldEmail {
		existEmail, err := s.checkEmailsExistForClients(inboundSvc, clients, nil)
		if err != nil {
			return false, err
		}
		if existEmail != "" {
			return false, common.NewError("Duplicate email:", existEmail)
		}
	}

	// Tunnel credentials and addresses are identity material. Partial edits
	// (enable/expiry/Telegram updates) must never rotate or erase them.
	if (oldInbound.Protocol == model.WireGuard || oldInbound.Protocol == model.AmneziaWG) && clientIndex >= 0 && clientIndex < len(oldClients) {
		old := oldClients[clientIndex]
		if clients[0].PrivateKey == "" {
			clients[0].PrivateKey = old.PrivateKey
		}
		if clients[0].PublicKey == "" {
			clients[0].PublicKey = old.PublicKey
		}
		if len(clients[0].AllowedIPs) == 0 {
			clients[0].AllowedIPs = old.AllowedIPs
		} else if normalized, nErr := normalizeWireguardAllowedIPs(clients[0].AllowedIPs); nErr != nil {
			return false, nErr
		} else {
			clients[0].AllowedIPs = normalized
		}
		if clients[0].PreSharedKey == "" {
			clients[0].PreSharedKey = old.PreSharedKey
		}
		if clients[0].KeepAlive == 0 {
			clients[0].KeepAlive = old.KeepAlive
		}
		if oldInbound.Protocol == model.AmneziaWG && clients[0].ForwardedPorts == "" {
			clients[0].ForwardedPorts = old.ForwardedPorts
		}
	}

	if oldInbound.Protocol == model.AmneziaWG {
		portCtx, pErr := inboundSvc.loadPortConflictContext(database.GetDB())
		if pErr != nil {
			return false, pErr
		}
		if hit := inboundSvc.checkForwardedPortsConflict(portCtx, clients[0].ForwardedPorts); hit != "" {
			return false, common.NewError("amneziawg: forwardedPorts collides with", hit)
		}
	}

	var oldSettings map[string]any
	err = json.Unmarshal([]byte(oldInbound.Settings), &oldSettings)
	if err != nil {
		return false, err
	}
	settingsClients := clientsFromSettings(oldSettings)
	var preservedCreated any
	var preservedSubID string
	if clientIndex >= 0 && clientIndex < len(settingsClients) {
		if oldMap, ok := settingsClients[clientIndex].(map[string]any); ok {
			if v, ok2 := oldMap["created_at"]; ok2 {
				preservedCreated = v
			}
			preservedSubID, _ = oldMap["subId"].(string)
		}
	}
	if len(interfaceClients) > 0 {
		if newMap, ok := interfaceClients[0].(map[string]any); ok {
			if preservedCreated == nil {
				preservedCreated = time.Now().Unix() * 1000
			}
			newMap["created_at"] = preservedCreated
			newMap["updated_at"] = time.Now().Unix() * 1000
			newSub, _ := newMap["subId"].(string)
			if strings.TrimSpace(newSub) == "" {
				if strings.TrimSpace(preservedSubID) != "" {
					newMap["subId"] = preservedSubID
				} else {
					newMap["subId"] = random.NumLower(16)
				}
			}
			interfaceClients[0] = newMap
		}
	}
	if oldInbound.Protocol == model.Shadowsocks {
		applyShadowsocksClientMethod(interfaceClients, oldSettings)
	}
	if oldInbound.Protocol == model.WireGuard || oldInbound.Protocol == model.AmneziaWG {
		if m, ok := interfaceClients[0].(map[string]any); ok {
			m["privateKey"] = clients[0].PrivateKey
			m["publicKey"] = clients[0].PublicKey
			m["allowedIPs"] = clients[0].AllowedIPs
			if clients[0].PreSharedKey != "" {
				m["preSharedKey"] = clients[0].PreSharedKey
			}
			if clients[0].KeepAlive > 0 {
				m["keepAlive"] = clients[0].KeepAlive
			}
			if oldInbound.Protocol == model.AmneziaWG && clients[0].ForwardedPorts != "" {
				m["forwardedPorts"] = clients[0].ForwardedPorts
			}
			interfaceClients[0] = m
		}
	}
	settingsClients[clientIndex] = interfaceClients[0]
	oldSettings["clients"] = settingsClients

	if oldInbound.Protocol == model.VLESS {
		hasVisionFlow := false
		for _, c := range settingsClients {
			cm, ok := c.(map[string]any)
			if !ok {
				continue
			}
			if flow, _ := cm["flow"].(string); flow == "xtls-rprx-vision" {
				hasVisionFlow = true
				break
			}
		}
		if !hasVisionFlow {
			delete(oldSettings, "testseed")
		}
	}

	newSettings, err := json.MarshalIndent(oldSettings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)
	db := database.GetDB()
	tx := db.Begin()
	if tx.Error != nil {
		return false, tx.Error
	}

	markDirty := false
	localRuntimeAttempted := false
	remoteRuntimeAttempted := false
	defer func() {
		if recovered := recover(); recovered != nil {
			tx.Rollback()
			panic(recovered)
		}
		if err != nil {
			tx.Rollback()
		} else if commitErr := tx.Commit().Error; commitErr != nil {
			err = fmt.Errorf("commit inbound client update: %w", commitErr)
		}
		if err != nil {
			// A failed transaction cannot undo a runtime call, and a commit
			// error can have an uncertain outcome. Request recovery against
			// the eventual DB state; neither flag proves quiescence.
			needRestart = needRestart || localRuntimeAttempted
			if remoteRuntimeAttempted && oldInbound.NodeID != nil {
				if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
					logger.Warning("mark node dirty after failed update:", dErr)
				}
			}
			return
		}
		// The runtime must see committed settings; applying against another DB
		// connection before commit can read stale peers or block on the writer.
		if oldInbound.NodeID == nil {
			if pppErr := reconcilePPPVPNRuntime(oldInbound); pppErr != nil {
				logger.Warning("PPP VPN: synchronous client reconcile failed:", pppErr)
				needRestart = true
			}
			switch oldInbound.Protocol {
			case model.TUIC:
				if inboundSvc.applyLocalTuic(oldInbound.Id) != nil {
					needRestart = true
				}
			case model.AmneziaWG:
				if inboundSvc.applyLocalAmneziaWG(oldInbound.Id) != nil {
					needRestart = true
				}
			}
		}
		if markDirty && oldInbound.NodeID != nil {
			if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty failed:", dErr)
			}
		}
	}()

	if len(clients[0].Email) > 0 {
		if len(oldEmail) > 0 {
			emailUnchanged := strings.EqualFold(oldEmail, clients[0].Email)
			targetExists := int64(0)
			if !emailUnchanged {
				if err = tx.Model(xray.ClientTraffic{}).Where("LOWER(TRIM(email)) = LOWER(TRIM(?))", strings.TrimSpace(clients[0].Email)).Count(&targetExists).Error; err != nil {
					return false, err
				}
			}
			if emailUnchanged || targetExists == 0 {
				err = inboundSvc.UpdateClientStat(tx, oldEmail, &clients[0])
				if err != nil {
					return false, err
				}
				err = inboundSvc.UpdateClientIPs(tx, oldEmail, clients[0].Email)
				if err != nil {
					return false, err
				}
			} else {
				stillUsed, sErr := inboundSvc.emailUsedByOtherInbounds(oldEmail, data.Id)
				if sErr != nil {
					return false, sErr
				}
				if !stillUsed {
					if err = inboundSvc.DelClientStat(tx, oldEmail); err != nil {
						return false, err
					}
					if err = inboundSvc.DelClientIPs(tx, oldEmail); err != nil {
						return false, err
					}
				}
				if err = inboundSvc.UpdateClientStat(tx, clients[0].Email, &clients[0]); err != nil {
					return false, err
				}
			}
		} else {
			inboundSvc.AddClientStat(tx, data.Id, &clients[0])
		}
	} else {
		stillUsed, err := inboundSvc.emailUsedByOtherInbounds(oldEmail, data.Id)
		if err != nil {
			return false, err
		}
		if !stillUsed {
			err = inboundSvc.DelClientStat(tx, oldEmail)
			if err != nil {
				return false, err
			}
			err = inboundSvc.DelClientIPs(tx, oldEmail)
			if err != nil {
				return false, err
			}
		}
	}
	needRestart = false
	if len(oldEmail) > 0 {
		if !isNativeProtocol(oldInbound.Protocol) {
			rt, push, dirty, perr := inboundSvc.nodePushPlan(oldInbound)
			if perr != nil {
				err = perr
				return false, err
			}
			if dirty {
				markDirty = true
			}
			if oldInbound.NodeID == nil {
				if !push {
					needRestart = true
				} else {
					if oldClients[clientIndex].Enable {
						localRuntimeAttempted = true
						err1 := rt.RemoveUser(context.Background(), oldInbound, oldEmail)
						if err1 == nil {
							logger.Debug("Old client deleted on", rt.Name(), ":", oldEmail)
						} else {
							logger.Debug("Error in deleting client on", rt.Name(), ":", err1)
							needRestart = true
						}
					}
					// A failed removal can mean the old handler or its sessions are
					// still active (including a retry returning not-found after a
					// timeout). Do not install a new credential before recovery.
					if clients[0].Enable && !needRestart {
						localRuntimeAttempted = true
						cipher := ""
						if oldInbound.Protocol == "shadowsocks" {
							cipher = oldSettings["method"].(string)
						}
						err1 := rt.AddUser(context.Background(), oldInbound, map[string]any{
							"email":    clients[0].Email,
							"id":       clients[0].ID,
							"security": clients[0].Security,
							"flow":     clients[0].Flow,
							"auth":     clients[0].Auth,
							"password": clients[0].Password,
							"cipher":   cipher,
						})
						if err1 == nil {
							logger.Debug("Client edited on", rt.Name(), ":", clients[0].Email)
						} else {
							logger.Debug("Error in adding client on", rt.Name(), ":", err1)
							needRestart = true
						}
					}
				}
			} else if push {
				remoteRuntimeAttempted = true
				if err1 := rt.UpdateUser(context.Background(), oldInbound, oldEmail, clients[0]); err1 != nil {
					logger.Warning("Error in updating client on", rt.Name(), ":", err1)
					markDirty = true
				}
			}
		}
	} else {
		logger.Debug("Client old email not found")
		needRestart = true
	}
	if err = tx.Save(oldInbound).Error; err != nil {
		return false, err
	}
	finalClients, gcErr := inboundSvc.GetClients(oldInbound)
	if gcErr != nil {
		err = gcErr
		return false, err
	}
	if err = s.SyncInbound(tx, oldInbound.Id, finalClients); err != nil {
		return false, err
	}
	return needRestart, nil
}

func (s *ClientService) DelInboundClientByEmail(inboundSvc *InboundService, inboundId int, email string, keepTraffic bool) (needRestart bool, err error) {
	defer lockInbound(inboundId).Unlock()

	if !keepTraffic {
		if err := rejectNegativeTrafficEvidence(database.GetDB(), []string{email}); err != nil {
			return false, err
		}
	}
	oldInbound, err := inboundSvc.GetInbound(inboundId)
	if err != nil {
		logger.Error("Load Old Data Error")
		return false, err
	}

	var settings map[string]any
	if err := json.Unmarshal([]byte(oldInbound.Settings), &settings); err != nil {
		return false, err
	}

	// Openvpn settings may carry no clients array at all — the client then
	// simply is not on this inbound (callers tolerate ErrClientNotInInbound).
	interfaceClients := clientsFromSettings(settings)

	var newClients []any
	needApiDel := false
	found := false

	for _, client := range interfaceClients {
		c, ok := client.(map[string]any)
		if !ok {
			continue
		}
		if cEmail, ok := c["email"].(string); ok && transferEmailKey(cEmail) == transferEmailKey(email) {
			found = true
			needApiDel, _ = c["enable"].(bool)
		} else {
			newClients = append(newClients, client)
		}
	}

	if !found {
		return false, fmt.Errorf("%w for email: %s", ErrClientNotInInbound, email)
	}
	// keepTraffic is the detach contract. It removes only this inbound edge and
	// keeps the cumulative usage record intact, unlike a destructive client
	// deletion which must retain the daemon-accounting fence.
	if !keepTraffic {
		if err := rejectUnprovenDaemonRemoval(database.GetDB(), []string{email}, []int{inboundId}); err != nil {
			return false, err
		}
	}
	db := database.GetDB()
	newClients = compactOrphans(db, newClients)
	if newClients == nil {
		newClients = []any{}
	}
	settings["clients"] = newClients
	newSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}

	oldInbound.Settings = string(newSettings)
	if isNativeProtocol(oldInbound.Protocol) {
		// Reject removal of the final enabled native credential before any
		// statistics or link row is changed, without discarding the generic
		// canonical payload for surviving clients.
		candidate := *oldInbound
		if err := normalizeNativeInboundSettings(&candidate); err != nil {
			return false, err
		}
	}

	emailShared, err := inboundSvc.emailUsedByOtherInbounds(email, inboundId)
	if err != nil {
		return false, err
	}

	if !emailShared && !keepTraffic {
		if err := inboundSvc.DelClientIPs(db, email); err != nil {
			logger.Error("Error in delete client IPs")
			return false, err
		}
	}

	markDirty := false
	remoteRemovalAttempted := false
	defer func() {
		if oldInbound.NodeID != nil && (markDirty || (err != nil && remoteRemovalAttempted)) {
			if dErr := (&NodeService{}).MarkNodeDirty(*oldInbound.NodeID); dErr != nil {
				logger.Warning("mark node dirty after client removal:", dErr)
			}
		}
	}()

	if len(email) > 0 {
		// Statistics are shared across inbounds, but authentication is not.
		// Retain shared counters while still removing this inbound's user.
		if !emailShared && !keepTraffic {
			traffic, err := inboundSvc.GetClientTrafficByEmail(email)
			if err != nil {
				return false, err
			}
			if traffic != nil {
				if err := inboundSvc.DelClientStat(db, email); err != nil {
					logger.Error("Delete stats Data Error")
					return false, err
				}
			}
		}

		if needApiDel && !isNativeProtocol(oldInbound.Protocol) {
			rt, push, dirty, perr := inboundSvc.nodePushPlan(oldInbound)
			if perr != nil {
				return false, perr
			}
			if dirty {
				markDirty = true
			}
			if oldInbound.NodeID == nil {
				if !push {
					needRestart = true
				} else if err1 := rt.RemoveUser(context.Background(), oldInbound, email); err1 == nil {
					logger.Debug("Client deleted on", rt.Name(), ":", email)
					needRestart = false
				} else {
					logger.Debug("Error in deleting client on", rt.Name(), ":", email)
					needRestart = true
				}
			} else if push {
				remoteRemovalAttempted = true
				if err1 := rt.DeleteUser(context.Background(), oldInbound, email); err1 != nil {
					logger.Warning("Error in deleting client on", rt.Name(), ":", err1)
					markDirty = true
				}
			}
		}
	}

	if err := db.Save(oldInbound).Error; err != nil {
		// A local runtime removal may have succeeded before persistence failed.
		return needRestart || (needApiDel && oldInbound.NodeID == nil), err
	}
	if err := reconcilePPPVPNRuntime(oldInbound); err != nil {
		logger.Warning("l2tp: synchronous client deletion reconcile failed:", err)
		needRestart = true
	}
	finalClients, gcErr := inboundSvc.GetClients(oldInbound)
	if gcErr != nil {
		return needRestart || oldInbound.NodeID == nil, gcErr
	}
	if err := s.SyncInbound(db, inboundId, finalClients); err != nil {
		return needRestart || oldInbound.NodeID == nil, err
	}
	if oldInbound.Protocol == model.AmneziaWG && oldInbound.NodeID == nil {
		if inboundSvc.applyLocalAmneziaWG(oldInbound.Id) != nil {
			needRestart = true
		}
	}
	if oldInbound.Protocol == model.TUIC && oldInbound.NodeID == nil {
		if inboundSvc.applyLocalTuic(oldInbound.Id) != nil {
			needRestart = true
		}
	}
	return needRestart, nil
}

func (s *ClientService) SetClientTelegramUserID(inboundSvc *InboundService, trafficId int, tgId int64) (bool, error) {
	traffic, inbound, err := inboundSvc.GetClientInboundByTrafficID(trafficId)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Traffic ID:", trafficId)
	}

	clientEmail := traffic.Email

	oldClients, err := inboundSvc.GetClients(inbound)
	if err != nil {
		return false, err
	}

	found := false
	for _, oldClient := range oldClients {
		if transferEmailKey(oldClient.Email) == transferEmailKey(clientEmail) {
			found = true
			break
		}
	}

	if !found {
		return false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = json.Unmarshal([]byte(inbound.Settings), &settings)
	if err != nil {
		return false, err
	}
	clients := settings["clients"].([]any)
	var newClients []any
	for client_index := range clients {
		c := clients[client_index].(map[string]any)
		if transferEmailKey(fmt.Sprint(c["email"])) == transferEmailKey(clientEmail) {
			c["tgId"] = tgId
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, err
	}
	inbound.Settings = string(modifiedSettings)
	needRestart, err := s.UpdateInboundClient(inboundSvc, inbound, clientEmail)
	return needRestart, err
}

func (s *ClientService) CheckIsEnabledByEmail(inboundSvc *InboundService, clientEmail string) (bool, error) {
	_, inbound, err := inboundSvc.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, err
	}
	if inbound == nil {
		return false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	clients, err := inboundSvc.GetClients(inbound)
	if err != nil {
		return false, err
	}

	isEnable := false

	for _, client := range clients {
		if transferEmailKey(client.Email) == transferEmailKey(clientEmail) {
			isEnable = client.Enable
			break
		}
	}

	return isEnable, err
}

func (s *ClientService) ToggleClientEnableByEmail(inboundSvc *InboundService, clientEmail string) (bool, bool, error) {
	_, inbound, err := inboundSvc.GetClientInboundByEmail(clientEmail)
	if err != nil {
		return false, false, err
	}
	if inbound == nil {
		return false, false, common.NewError("Inbound Not Found For Email:", clientEmail)
	}

	oldClients, err := inboundSvc.GetClients(inbound)
	if err != nil {
		return false, false, err
	}

	found := false
	clientOldEnabled := false

	for _, oldClient := range oldClients {
		if transferEmailKey(oldClient.Email) == transferEmailKey(clientEmail) {
			found = true
			clientOldEnabled = oldClient.Enable
			break
		}
	}

	if !found {
		return false, false, common.NewError("Client Not Found For Email:", clientEmail)
	}

	var settings map[string]any
	err = json.Unmarshal([]byte(inbound.Settings), &settings)
	if err != nil {
		return false, false, err
	}
	clients := settings["clients"].([]any)
	var newClients []any
	for client_index := range clients {
		c := clients[client_index].(map[string]any)
		if transferEmailKey(fmt.Sprint(c["email"])) == transferEmailKey(clientEmail) {
			c["enable"] = !clientOldEnabled
			c["updated_at"] = time.Now().Unix() * 1000
			newClients = append(newClients, any(c))
		}
	}
	settings["clients"] = newClients
	modifiedSettings, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return false, false, err
	}
	inbound.Settings = string(modifiedSettings)

	needRestart, err := s.UpdateInboundClient(inboundSvc, inbound, clientEmail)
	if err != nil {
		return false, needRestart, err
	}

	return !clientOldEnabled, needRestart, nil
}

func (s *ClientService) SetClientEnableByEmail(inboundSvc *InboundService, clientEmail string, enable bool) (bool, bool, error) {
	current, err := s.CheckIsEnabledByEmail(inboundSvc, clientEmail)
	if err != nil {
		return false, false, err
	}
	if current == enable {
		return false, false, nil
	}
	newEnabled, needRestart, err := s.ToggleClientEnableByEmail(inboundSvc, clientEmail)
	if err != nil {
		return false, needRestart, err
	}
	return newEnabled == enable, needRestart, nil
}

// applyClientFieldByEmail loads the inbound currently hosting clientEmail,
// confirms the client exists, applies mutate to the matching client (plus a
// refreshed updated_at), and hands a single-client update payload to
// UpdateInboundClient. The rebuilt clients array intentionally contains only
// the matched client — that is the input contract UpdateInboundClient expects
// (clients[0] is the new data; clientEmail locates the row to replace). It
// backs the single-field by-email setters below.
// applyClientFieldByEmail mutates a client field on every inbound the email is
// attached to. A multi-inbound client is one logical identity: patching only
// the first inbound's JSON would leave the siblings stale, and the next
// SyncInbound over a stale sibling would revert the edit in the normalized
// records (#5039).
func (s *ClientService) applyClientFieldByEmail(inboundSvc *InboundService, clientEmail string, mutate func(c map[string]any)) (bool, error) {
	inboundIds, err := s.GetInboundIdsForEmail(database.GetDB(), clientEmail)
	if err != nil {
		return false, err
	}
	if len(inboundIds) == 0 {
		// Legacy fallback for clients that only live in the inbound JSON and
		// were never normalized into client_inbounds.
		_, inbound, gErr := inboundSvc.GetClientInboundByEmail(clientEmail)
		if gErr != nil {
			return false, gErr
		}
		if inbound == nil {
			return false, common.NewError("Inbound Not Found For Email:", clientEmail)
		}
		inboundIds = []int{inbound.Id}
	}

	needRestart := false
	found := false
	for _, ibId := range inboundIds {
		inbound, gErr := inboundSvc.GetInbound(ibId)
		if gErr != nil {
			return needRestart, gErr
		}

		var settings map[string]any
		if uErr := json.Unmarshal([]byte(inbound.Settings), &settings); uErr != nil {
			return needRestart, uErr
		}
		clients, _ := settings["clients"].([]any)
		// UpdateInboundClient expects a single-client payload, so keep only the
		// matching entry in the scratch copy; it splices the result back into
		// the inbound's full client list itself.
		var newClients []any
		for client_index := range clients {
			c, ok := clients[client_index].(map[string]any)
			if !ok {
				continue
			}
			if transferEmailKey(fmt.Sprint(c["email"])) == transferEmailKey(clientEmail) {
				mutate(c)
				c["updated_at"] = time.Now().Unix() * 1000
				newClients = append(newClients, any(c))
			}
		}
		if len(newClients) == 0 {
			continue
		}
		found = true
		settings["clients"] = newClients
		modifiedSettings, mErr := json.MarshalIndent(settings, "", "  ")
		if mErr != nil {
			return needRestart, mErr
		}
		inbound.Settings = string(modifiedSettings)
		nr, uErr := s.UpdateInboundClient(inboundSvc, inbound, clientEmail)
		needRestart = needRestart || nr
		if uErr != nil {
			return needRestart, uErr
		}
	}

	if !found {
		return needRestart, common.NewError("Client Not Found For Email:", clientEmail)
	}
	return needRestart, nil
}

func (s *ClientService) ResetClientIpLimitByEmail(inboundSvc *InboundService, clientEmail string, count int) (bool, error) {
	return s.applyClientFieldByEmail(inboundSvc, clientEmail, func(c map[string]any) {
		c["limitIp"] = count
	})
}

func (s *ClientService) ResetClientExpiryTimeByEmail(inboundSvc *InboundService, clientEmail string, expiry_time int64) (bool, error) {
	return s.applyClientFieldByEmail(inboundSvc, clientEmail, func(c map[string]any) {
		c["expiryTime"] = expiry_time
	})
}

func (s *ClientService) ResetClientTrafficLimitByEmail(inboundSvc *InboundService, clientEmail string, totalGB int) (bool, error) {
	if totalGB < 0 {
		return false, common.NewError("totalGB must be >= 0")
	}
	return s.applyClientFieldByEmail(inboundSvc, clientEmail, func(c map[string]any) {
		c["totalGB"] = totalGB * 1024 * 1024 * 1024
	})
}
