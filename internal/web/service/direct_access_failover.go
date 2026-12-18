package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/logger"
)

const (
	directAccessFailoverThreshold  = 2
	directAccessFailoverMaxBackups = 8
)

// DirectAccessFailoverGroupInput deliberately contains no primary tag. The
// primary is derived from the current fixed inbound route, so an operator
// cannot accidentally configure a backup set for a route other than the one
// they selected in the panel.
type DirectAccessFailoverGroupInput struct {
	Location           string   `json:"location"`
	InboundTag         string   `json:"inboundTag"`
	BackupOutboundTags []string `json:"backupOutboundTags"`
	// NotifyOnFailover is opt-in. When enabled, automatic transitions and
	// explicit safe returns use already-configured administrator channels.
	NotifyOnFailover bool `json:"notifyOnFailover"`
}

// DirectAccessFailoverGroupView is safe to return to the browser: it exposes
// route labels and operational evidence only, never WireGuard credentials or
// raw outbound settings.
type DirectAccessFailoverGroupView struct {
	ID                  int      `json:"id"`
	Location            string   `json:"location"`
	InboundTag          string   `json:"inboundTag"`
	PrimaryOutboundTag  string   `json:"primaryOutboundTag"`
	BackupOutboundTags  []string `json:"backupOutboundTags"`
	BalancerTag         string   `json:"balancerTag"`
	VerifiedCountryCode string   `json:"verifiedCountryCode,omitempty"`
	Enabled             bool     `json:"enabled"`
	ActiveOutboundTag   string   `json:"activeOutboundTag,omitempty"`
	ConsecutiveFailures int      `json:"consecutiveFailures"`
	CooldownUntil       int64    `json:"cooldownUntil,omitempty"`
	NotifyOnFailover    bool     `json:"notifyOnFailover"`
	LastHealthCheckAt   int64    `json:"lastHealthCheckAt,omitempty"`
	LastFailoverAt      int64    `json:"lastFailoverAt,omitempty"`
	LastError           string   `json:"lastError,omitempty"`
}

var directAccessFailoverMu sync.Mutex

func directAccessFailoverGroupView(row model.DirectAccessFailoverGroup) (DirectAccessFailoverGroupView, error) {
	backups, err := decodeDirectAccessBackupTags(row.BackupOutboundTags)
	if err != nil {
		return DirectAccessFailoverGroupView{}, fmt.Errorf("invalid failover group %d: %w", row.ID, err)
	}
	return DirectAccessFailoverGroupView{
		ID:                  row.ID,
		Location:            row.Location,
		InboundTag:          row.InboundTag,
		PrimaryOutboundTag:  row.PrimaryOutboundTag,
		BackupOutboundTags:  backups,
		BalancerTag:         row.BalancerTag,
		VerifiedCountryCode: row.VerifiedCountryCode,
		Enabled:             row.Enabled,
		ActiveOutboundTag:   row.ActiveOutboundTag,
		ConsecutiveFailures: row.ConsecutiveFailures,
		CooldownUntil:       row.CooldownUntil,
		NotifyOnFailover:    row.NotifyOnFailover,
		LastHealthCheckAt:   row.LastHealthCheckAt,
		LastFailoverAt:      row.LastFailoverAt,
		LastError:           row.LastError,
	}, nil
}

func decodeDirectAccessBackupTags(raw string) ([]string, error) {
	var tags []string
	if err := json.Unmarshal([]byte(raw), &tags); err != nil {
		return nil, err
	}
	return normalizeDirectAccessTags(tags, false)
}

func normalizeDirectAccessTags(tags []string, allowEmpty bool) ([]string, error) {
	if len(tags) == 0 && !allowEmpty {
		return nil, fmt.Errorf("at least one backup egress is required")
	}
	if len(tags) > directAccessFailoverMaxBackups {
		return nil, fmt.Errorf("at most %d backup egresses are allowed", directAccessFailoverMaxBackups)
	}
	seen := make(map[string]struct{}, len(tags))
	result := make([]string, 0, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" || len(tag) > 128 || strings.ContainsAny(tag, "\r\n") {
			return nil, fmt.Errorf("invalid outbound tag")
		}
		if _, exists := seen[tag]; exists {
			return nil, fmt.Errorf("backup egresses must be unique")
		}
		seen[tag] = struct{}{}
		result = append(result, tag)
	}
	return result, nil
}

func directAccessFailoverCandidates(group model.DirectAccessFailoverGroup) ([]string, error) {
	primary := strings.TrimSpace(group.PrimaryOutboundTag)
	if primary == "" {
		return nil, fmt.Errorf("primary egress is missing")
	}
	backups, err := decodeDirectAccessBackupTags(group.BackupOutboundTags)
	if err != nil {
		return nil, err
	}
	for _, backup := range backups {
		if backup == primary {
			return nil, fmt.Errorf("primary egress cannot also be a backup")
		}
	}
	return append([]string{primary}, backups...), nil
}

func directAccessFailoverBalancerTag(inboundTag string) string {
	digest := sha256.Sum256([]byte(inboundTag))
	return "phoenix-direct-" + hex.EncodeToString(digest[:8])
}

func (s *DirectAccessService) loadFailoverGroups() ([]model.DirectAccessFailoverGroup, error) {
	var rows []model.DirectAccessFailoverGroup
	if err := database.GetDB().Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListFailoverGroups returns staged and activated groups without exposing raw
// Xray outbound settings.
func (s *DirectAccessService) ListFailoverGroups() ([]DirectAccessFailoverGroupView, error) {
	rows, err := s.loadFailoverGroups()
	if err != nil {
		return nil, err
	}
	views := make([]DirectAccessFailoverGroupView, 0, len(rows))
	for _, row := range rows {
		view, err := directAccessFailoverGroupView(row)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

// CreateFailoverGroup stages an explicit backup set. This has no effect on
// Xray or any user connection; activation is a separate, recently-authenticated
// action after every candidate has been health-verified.
func (s *DirectAccessService) CreateFailoverGroup(in DirectAccessFailoverGroupInput) (*DirectAccessFailoverGroupView, error) {
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	location := strings.TrimSpace(in.Location)
	inboundTag := strings.TrimSpace(in.InboundTag)
	if location == "" || len(location) > 96 {
		return nil, fmt.Errorf("location label is required and must be at most 96 characters")
	}
	if inboundTag == "" || len(inboundTag) > 128 || strings.ContainsAny(inboundTag, "\r\n") {
		return nil, fmt.Errorf("invalid inbound tag")
	}
	backups, err := normalizeDirectAccessTags(in.BackupOutboundTags, false)
	if err != nil {
		return nil, err
	}

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	primary, err := validateDirectAccessFailoverConfiguration(template, inbounds, inboundTag, backups)
	if err != nil {
		return nil, err
	}
	encodedBackups, err := json.Marshal(backups)
	if err != nil {
		return nil, err
	}

	row := model.DirectAccessFailoverGroup{
		Location:           location,
		InboundTag:         inboundTag,
		PrimaryOutboundTag: primary,
		BackupOutboundTags: string(encodedBackups),
		BalancerTag:        directAccessFailoverBalancerTag(inboundTag),
		NotifyOnFailover:   in.NotifyOnFailover,
	}
	if err := database.GetDB().Create(&row).Error; err != nil {
		return nil, err
	}
	s.recordDirectAccessFailoverEvent(row, "staged", "", row.PrimaryOutboundTag, "", "explicit backup group staged; no route was changed")
	view, err := directAccessFailoverGroupView(row)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func validateDirectAccessFailoverConfiguration(template directAccessTemplate, inbounds []directAccessInbound, inboundTag string, backups []string) (string, error) {
	outboundsByTag := directAccessOutboundsByTag(template)
	var inbound *directAccessInbound
	for i := range inbounds {
		if inbounds[i].Tag == inboundTag {
			inbound = &inbounds[i]
			break
		}
	}
	if inbound == nil || !inbound.Enable {
		return "", fmt.Errorf("the selected inbound must be a local enabled inbound")
	}
	route := resolveDirectAccessRoute(template.Routing.Rules, inboundTag, outboundsByTag)
	if route.Kind != "fixed" || !route.UsesWireGuard || route.OutboundTag == "" {
		return "", fmt.Errorf("the selected inbound must have one fixed WireGuard route")
	}
	if route.RuleIndex < 0 || route.RuleIndex >= len(template.Routing.Rules) || !directAccessRuleHasOnlyInbound(template.Routing.Rules[route.RuleIndex], inboundTag) {
		return "", fmt.Errorf("the fixed WireGuard route must belong only to the selected inbound")
	}
	for _, tag := range backups {
		if tag == route.OutboundTag {
			return "", fmt.Errorf("the primary egress cannot also be a backup")
		}
		outbound := outboundsByTag[tag]
		protocol, _ := outbound["protocol"].(string)
		if protocol != "wireguard" {
			return "", fmt.Errorf("backup %q is not a configured WireGuard egress", tag)
		}
	}
	return route.OutboundTag, nil
}

func directAccessOutboundsByTag(template directAccessTemplate) map[string]map[string]any {
	outboundsByTag := make(map[string]map[string]any, len(template.Outbounds))
	for _, item := range template.Outbounds {
		tag, _ := item["tag"].(string)
		if tag != "" {
			outboundsByTag[tag] = item
		}
	}
	return outboundsByTag
}

func directAccessRuleHasOnlyInbound(rule map[string]any, inboundTag string) bool {
	var tags []string
	switch raw := rule["inboundTag"].(type) {
	case string:
		tags = []string{raw}
	case []string:
		tags = raw
	case []any:
		for _, item := range raw {
			if tag, ok := item.(string); ok {
				tags = append(tags, tag)
			}
		}
	}
	return len(tags) == 1 && tags[0] == inboundTag && !directAccessRuleIsConditional(rule)
}

// ActivateFailoverGroup is the only path that changes a configured route. It
// first proves every explicitly selected WireGuard route healthy with the same
// observed egress country, then installs one private Xray balancer and pins it
// to the existing primary. Future automatic switches use only the balancer API
// (no route rewrites, WireGuard edits, firewall changes or restarts).
func (s *DirectAccessService) ActivateFailoverGroup(id int) (*DirectAccessFailoverGroupView, error) {
	// Keep the same lock order as the scheduled worker: probe serialization
	// first, then the mutation lock. This prevents a health refresh from
	// observing a route midway through an explicit activation.
	directAccessProbeMu.Lock()
	defer directAccessProbeMu.Unlock()
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	group, err := directAccessFailoverGroupByID(id)
	if err != nil {
		return nil, err
	}
	if group.Enabled {
		return nil, fmt.Errorf("this same-location failover group is already active")
	}
	if !s.xrayService.IsXrayRunning() {
		return nil, fmt.Errorf("Xray must be running before a failover group can be activated")
	}

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	backups, err := decodeDirectAccessBackupTags(group.BackupOutboundTags)
	if err != nil {
		return nil, err
	}
	primary, err := validateDirectAccessFailoverConfiguration(template, inbounds, group.InboundTag, backups)
	if err != nil {
		return nil, err
	}
	if primary != group.PrimaryOutboundTag {
		return nil, fmt.Errorf("the selected inbound no longer uses the group primary egress; review the group before activating it")
	}
	candidates, err := directAccessFailoverCandidates(group)
	if err != nil {
		return nil, err
	}
	if err := s.probeWireGuardTags(template, candidates); err != nil {
		return nil, err
	}
	country, err := provenDirectAccessGroupCountry(candidates, directAccessHealthSnapshot(), "")
	if err != nil {
		return nil, err
	}

	rawTemplate, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	rawTemplate = UnwrapXrayTemplateConfig(rawTemplate)
	updatedTemplate, err := enableDirectAccessFailoverInTemplate(rawTemplate, group)
	if err != nil {
		return nil, err
	}
	if err := s.applyDirectAccessTemplate(rawTemplate, updatedTemplate); err != nil {
		return nil, err
	}
	if err := s.xrayService.OverrideBalancer(group.BalancerTag, group.PrimaryOutboundTag); err != nil {
		s.rollbackDirectAccessTemplate(rawTemplate)
		return nil, fmt.Errorf("pin same-location failover to its primary egress: %w", err)
	}

	now := time.Now().UnixMilli()
	updates := map[string]any{
		"enabled":               true,
		"active_outbound_tag":   group.PrimaryOutboundTag,
		"verified_country_code": country,
		"consecutive_failures":  0,
		"last_health_check_at":  now,
		"last_error":            "",
	}
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", group.ID).Updates(updates).Error; err != nil {
		s.rollbackDirectAccessTemplate(rawTemplate)
		return nil, err
	}
	group.Enabled = true
	group.ActiveOutboundTag = group.PrimaryOutboundTag
	group.VerifiedCountryCode = country
	group.ConsecutiveFailures = 0
	group.LastHealthCheckAt = now
	group.LastError = ""
	s.recordDirectAccessFailoverEvent(group, "activated", group.PrimaryOutboundTag, group.PrimaryOutboundTag, country, "explicitly activated after every selected egress proved the same country")
	s.recordDirectAccessFailoverAudit("ACTIVATE_DIRECT_ACCESS_FAILOVER", group, group.PrimaryOutboundTag, group.PrimaryOutboundTag)
	view, err := directAccessFailoverGroupView(group)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// DeactivateFailoverGroup restores only the exact generated balancer route.
// If an administrator edited that route independently, the operation refuses
// rather than guessing which configuration should replace their change.
func (s *DirectAccessService) DeactivateFailoverGroup(id int) (*DirectAccessFailoverGroupView, error) {
	directAccessProbeMu.Lock()
	defer directAccessProbeMu.Unlock()
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	group, err := directAccessFailoverGroupByID(id)
	if err != nil {
		return nil, err
	}
	if !group.Enabled {
		return nil, fmt.Errorf("this same-location failover group is not active")
	}
	if !s.xrayService.IsXrayRunning() {
		return nil, fmt.Errorf("Xray must be running before a failover group can be deactivated")
	}
	rawTemplate, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	rawTemplate = UnwrapXrayTemplateConfig(rawTemplate)
	updatedTemplate, err := disableDirectAccessFailoverInTemplate(rawTemplate, group)
	if err != nil {
		return nil, err
	}
	if err := s.applyDirectAccessTemplate(rawTemplate, updatedTemplate); err != nil {
		return nil, err
	}

	updates := map[string]any{
		"enabled":              false,
		"active_outbound_tag":  group.PrimaryOutboundTag,
		"consecutive_failures": 0,
		"cooldown_until":       0,
		"last_error":           "",
	}
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", group.ID).Updates(updates).Error; err != nil {
		s.rollbackDirectAccessTemplate(rawTemplate)
		return nil, err
	}
	oldActive := group.ActiveOutboundTag
	group.Enabled = false
	group.ActiveOutboundTag = group.PrimaryOutboundTag
	group.ConsecutiveFailures = 0
	group.CooldownUntil = 0
	group.LastError = ""
	s.recordDirectAccessFailoverEvent(group, "deactivated", oldActive, group.PrimaryOutboundTag, group.VerifiedCountryCode, "explicitly restored the fixed primary route")
	s.recordDirectAccessFailoverAudit("DEACTIVATE_DIRECT_ACCESS_FAILOVER", group, oldActive, group.PrimaryOutboundTag)
	view, err := directAccessFailoverGroupView(group)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func (s *DirectAccessService) DeleteFailoverGroup(id int) error {
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	group, err := directAccessFailoverGroupByID(id)
	if err != nil {
		return err
	}
	if group.Enabled {
		return fmt.Errorf("deactivate this same-location failover group before deleting it")
	}
	db := database.GetDB()
	if err := db.Where("failover_group_id = ?", group.ID).Delete(&model.DirectAccessFailoverEvent{}).Error; err != nil {
		return err
	}
	return db.Delete(&model.DirectAccessFailoverGroup{}, group.ID).Error
}

func directAccessFailoverGroupByID(id int) (model.DirectAccessFailoverGroup, error) {
	if id < 1 {
		return model.DirectAccessFailoverGroup{}, fmt.Errorf("invalid failover group id")
	}
	var group model.DirectAccessFailoverGroup
	if err := database.GetDB().First(&group, id).Error; err != nil {
		return group, err
	}
	return group, nil
}

func provenDirectAccessGroupCountry(candidates []string, health map[string]DirectAccessHealth, expected string) (string, error) {
	country := strings.ToUpper(strings.TrimSpace(expected))
	for _, tag := range candidates {
		result, ok := health[tag]
		if !ok || !result.Success {
			return "", fmt.Errorf("egress %q has no successful current health proof", tag)
		}
		if strings.TrimSpace(result.EgressIP) == "" {
			return "", fmt.Errorf("egress %q did not report an egress IP", tag)
		}
		observed := strings.ToUpper(strings.TrimSpace(result.CountryCode))
		if observed == "" {
			return "", fmt.Errorf("egress %q did not report an egress country", tag)
		}
		if country == "" {
			country = observed
		}
		if country != observed {
			return "", fmt.Errorf("egress %q reports %s, not the proven location country %s", tag, observed, country)
		}
	}
	if country == "" {
		return "", fmt.Errorf("no egress country proof is available")
	}
	return country, nil
}

func (s *DirectAccessService) applyDirectAccessTemplate(previous, next string) error {
	if err := s.xraySettingService.SaveXraySetting(next); err != nil {
		return err
	}
	if err := s.xrayService.RestartXray(false); err != nil {
		s.rollbackDirectAccessTemplate(previous)
		return fmt.Errorf("apply same-location failover configuration: %w", err)
	}
	return nil
}

func (s *DirectAccessService) rollbackDirectAccessTemplate(previous string) {
	if err := s.xraySettingService.SaveXraySetting(previous); err != nil {
		logger.Errorf("smart direct: rollback template: %v", err)
		return
	}
	if err := s.xrayService.RestartXray(false); err != nil {
		logger.Errorf("smart direct: rollback Xray configuration: %v", err)
	}
}

func (s *DirectAccessService) recordDirectAccessFailoverAudit(action string, group model.DirectAccessFailoverGroup, from, to string) {
	s.auditLogService.Record(&model.AuditLog{
		ActorType: "system",
		ActorName: "SmartDirect",
		Action:    action,
		Module:    "xray",
		Target:    fmt.Sprintf("%s: %s -> %s", group.Location, from, to),
		Status:    200,
	})
}

// reconcileDirectAccessFailovers performs the automatic half of an already
// activated group. It never saves the Xray template or restarts a process: the
// only runtime action is a balancer override to an explicit, recently-proven
// same-location candidate.
func (s *DirectAccessService) reconcileDirectAccessFailovers(template directAccessTemplate, groups []model.DirectAccessFailoverGroup, health map[string]DirectAccessHealth) {
	if !s.xrayService.IsXrayRunning() {
		return
	}
	for _, group := range groups {
		if !group.Enabled {
			continue
		}
		active := strings.TrimSpace(group.ActiveOutboundTag)
		if err := validateActiveDirectAccessFailover(template, group); err != nil {
			s.recordDirectAccessFailoverCondition(group, "configuration-error", active, "", err.Error())
			s.setDirectAccessFailoverError(group.ID, err.Error())
			continue
		}
		candidates, err := directAccessFailoverCandidates(group)
		if err != nil {
			s.recordDirectAccessFailoverCondition(group, "configuration-error", active, "", err.Error())
			s.setDirectAccessFailoverError(group.ID, err.Error())
			continue
		}
		activeHealth, known := health[active]
		now := time.Now().UnixMilli()
		if !known {
			const reason = "active egress has no current health result"
			s.recordDirectAccessFailoverCondition(group, "health-evidence-missing", active, "", reason)
			s.setDirectAccessFailoverHealthCheck(group.ID, now, group.ConsecutiveFailures, reason)
			continue
		}
		if activeHealth.Success {
			if strings.TrimSpace(activeHealth.EgressIP) == "" || strings.ToUpper(strings.TrimSpace(activeHealth.CountryCode)) != strings.ToUpper(strings.TrimSpace(group.VerifiedCountryCode)) {
				const reason = "active egress no longer has current verified location evidence"
				s.recordDirectAccessFailoverCondition(group, "location-evidence-lost", active, "", reason)
				s.setDirectAccessFailoverHealthCheck(group.ID, now, group.ConsecutiveFailures, reason)
				continue
			}
			s.setDirectAccessFailoverHealthCheck(group.ID, now, 0, "")
			continue
		}

		failures := group.ConsecutiveFailures + 1
		failureReason := nonEmpty(strings.TrimSpace(activeHealth.Error), "active egress health check failed")
		if failures < directAccessFailoverThreshold {
			reason := fmt.Sprintf("health check failure %d of %d: %s", failures, directAccessFailoverThreshold, failureReason)
			s.recordDirectAccessFailoverCondition(group, "probe-failure", active, "", reason)
			s.setDirectAccessFailoverHealthCheck(group.ID, now, failures, reason)
			continue
		}
		if directAccessFailoverCooldownActive(group, now) {
			const reason = "automatic same-location failover is cooling down after a recent switch"
			s.recordDirectAccessFailoverCondition(group, "cooldown", active, "", reason)
			s.setDirectAccessFailoverHealthCheck(group.ID, now, failures, reason)
			continue
		}
		// An automatic transition may never return an already-failed-over group
		// to primary. Primary recovery is a deliberate, recent-auth operation
		// with a fresh proof via ReturnFailoverGroupToPrimary, not a scheduler
		// side effect that can make a flapping location oscillate.
		next := selectHealthySameLocationBackup(directAccessAutomaticFailoverCandidates(candidates, group.PrimaryOutboundTag, active), active, health, group.VerifiedCountryCode)
		if next == "" {
			const reason = "no healthy, country-verified same-location backup is available"
			s.recordDirectAccessFailoverCondition(group, "no-eligible-backup", active, "", reason)
			s.setDirectAccessFailoverHealthCheck(group.ID, now, failures, reason)
			continue
		}
		if err := s.xrayService.OverrideBalancer(group.BalancerTag, next); err != nil {
			reason := fmt.Sprintf("switch balancer: %v", err)
			s.recordDirectAccessFailoverCondition(group, "balancer-switch-failed", active, next, reason)
			s.setDirectAccessFailoverHealthCheck(group.ID, now, failures, reason)
			continue
		}
		cooldownUntil := time.UnixMilli(now).Add(directAccessFailoverCooldown).UnixMilli()
		if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", group.ID).Updates(map[string]any{
			"active_outbound_tag":  next,
			"consecutive_failures": 0,
			"cooldown_until":       cooldownUntil,
			"last_health_check_at": now,
			"last_failover_at":     now,
			"last_error":           "",
		}).Error; err != nil {
			// Keep durable state and the running balancer aligned. A failed
			// persistence write must not leave an invisible runtime transition.
			if restoreErr := s.xrayService.OverrideBalancer(group.BalancerTag, active); restoreErr != nil {
				logger.Errorf("smart direct: restore balancer %s after failover persistence error: %v", group.BalancerTag, restoreErr)
			}
			logger.Errorf("smart direct: persist failover %d: %v", group.ID, err)
			continue
		}
		group.ActiveOutboundTag = next
		group.ConsecutiveFailures = 0
		group.CooldownUntil = cooldownUntil
		group.LastHealthCheckAt = now
		group.LastFailoverAt = now
		group.LastError = ""
		reason := fmt.Sprintf("active egress failed %d health checks; selected a healthy country-verified backup", failures)
		s.recordDirectAccessFailoverEvent(group, "automatic-failover", active, next, group.VerifiedCountryCode, reason)
		s.recordDirectAccessFailoverAudit("FAILOVER_DIRECT_ACCESS_SAME_LOCATION", group, active, next)
		go s.notifyDirectAccessFailover(group, active, next, group.VerifiedCountryCode, true)
	}
}

// directAccessAutomaticFailoverCandidates deliberately removes primary when a
// backup is active. Returning to a recovered primary is manual and proof-gated
// so scheduler races cannot oscillate a flapping route.
func directAccessAutomaticFailoverCandidates(candidates []string, primary, active string) []string {
	if strings.TrimSpace(active) == strings.TrimSpace(primary) {
		return candidates
	}
	filtered := make([]string, 0, len(candidates))
	for _, tag := range candidates {
		if strings.TrimSpace(tag) != strings.TrimSpace(primary) {
			filtered = append(filtered, tag)
		}
	}
	return filtered
}

func selectHealthySameLocationBackup(candidates []string, active string, health map[string]DirectAccessHealth, country string) string {
	bestTag := ""
	bestDelay := int64(1<<62 - 1)
	for _, tag := range candidates {
		if tag == active {
			continue
		}
		result, ok := health[tag]
		if !ok || !result.Success || strings.TrimSpace(result.EgressIP) == "" || strings.ToUpper(strings.TrimSpace(result.CountryCode)) != strings.ToUpper(strings.TrimSpace(country)) {
			continue
		}
		delay := result.Delay
		if delay <= 0 {
			delay = 1<<62 - 1
		}
		if bestTag == "" || delay < bestDelay {
			bestTag = tag
			bestDelay = delay
		}
	}
	return bestTag
}

func validateActiveDirectAccessFailover(template directAccessTemplate, group model.DirectAccessFailoverGroup) error {
	route := resolveDirectAccessRoute(template.Routing.Rules, group.InboundTag, directAccessOutboundsByTag(template))
	if route.Kind != "balancer" || route.BalancerTag != group.BalancerTag {
		return fmt.Errorf("managed inbound route no longer points to its same-location failover balancer")
	}
	candidates, err := directAccessFailoverCandidates(group)
	if err != nil {
		return err
	}
	outbounds := directAccessOutboundsByTag(template)
	for _, tag := range candidates {
		protocol, _ := outbounds[tag]["protocol"].(string)
		if protocol != "wireguard" {
			return fmt.Errorf("configured candidate %q is no longer a WireGuard egress", tag)
		}
	}
	return nil
}

func (s *DirectAccessService) setDirectAccessFailoverError(id int, message string) {
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", id).Update("last_error", truncateDirectAccessFailoverError(message)).Error; err != nil {
		logger.Errorf("smart direct: record failover group error: %v", err)
	}
}

func (s *DirectAccessService) setDirectAccessFailoverHealthCheck(id int, checkedAt int64, failures int, message string) {
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", id).Updates(map[string]any{
		"last_health_check_at": checkedAt,
		"consecutive_failures": failures,
		"last_error":           truncateDirectAccessFailoverError(message),
	}).Error; err != nil {
		logger.Errorf("smart direct: record failover group health: %v", err)
	}
}

func truncateDirectAccessFailoverError(message string) string {
	message = strings.TrimSpace(message)
	if len(message) > 512 {
		return message[:512]
	}
	return message
}

func (s *DirectAccessService) restoreDirectAccessFailoverOverrides(template directAccessTemplate, groups []model.DirectAccessFailoverGroup) {
	if !s.xrayService.IsXrayRunning() {
		return
	}
	for _, group := range groups {
		if !group.Enabled || group.BalancerTag == "" || group.ActiveOutboundTag == "" {
			continue
		}
		if err := validateActiveDirectAccessFailover(template, group); err != nil {
			s.setDirectAccessFailoverError(group.ID, err.Error())
			continue
		}
		if err := s.xrayService.OverrideBalancer(group.BalancerTag, group.ActiveOutboundTag); err != nil {
			// Xray may just be starting or an operator may have removed the
			// generated balancer manually. Do not alter config in either case.
			logger.Debugf("smart direct: restore balancer %s: %v", group.BalancerTag, err)
		}
	}
}

func enableDirectAccessFailoverInTemplate(raw string, group model.DirectAccessFailoverGroup) (string, error) {
	root, routing, rules, err := mutableDirectAccessRouting(raw)
	if err != nil {
		return "", err
	}
	match := -1
	for i, rawRule := range rules {
		rule, ok := rawRule.(map[string]any)
		if !ok || !directAccessRuleHasOnlyInbound(rule, group.InboundTag) {
			continue
		}
		if outboundTag, _ := rule["outboundTag"].(string); outboundTag == group.PrimaryOutboundTag {
			match = i
			break
		}
	}
	if match < 0 {
		return "", fmt.Errorf("the fixed primary route changed before activation")
	}

	balancers, err := mutableDirectAccessBalancers(routing)
	if err != nil {
		return "", err
	}
	for _, rawBalancer := range balancers {
		if balancer, ok := rawBalancer.(map[string]any); ok {
			if tag, _ := balancer["tag"].(string); tag == group.BalancerTag {
				return "", fmt.Errorf("the managed failover balancer tag is already in use")
			}
		}
	}
	candidates, err := directAccessFailoverCandidates(group)
	if err != nil {
		return "", err
	}
	rule := rules[match].(map[string]any)
	delete(rule, "outboundTag")
	rule["balancerTag"] = group.BalancerTag
	balancers = append(balancers, map[string]any{
		"tag":      group.BalancerTag,
		"selector": candidates,
		"strategy": map[string]any{"type": "random"},
	})
	routing["rules"] = rules
	routing["balancers"] = balancers
	root["routing"] = routing
	encoded, err := json.Marshal(root)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func disableDirectAccessFailoverInTemplate(raw string, group model.DirectAccessFailoverGroup) (string, error) {
	root, routing, rules, err := mutableDirectAccessRouting(raw)
	if err != nil {
		return "", err
	}
	match := -1
	for i, rawRule := range rules {
		rule, ok := rawRule.(map[string]any)
		if !ok || !directAccessRuleHasOnlyInbound(rule, group.InboundTag) {
			continue
		}
		if balancerTag, _ := rule["balancerTag"].(string); balancerTag == group.BalancerTag {
			match = i
			break
		}
	}
	if match < 0 {
		return "", fmt.Errorf("the managed failover route was changed outside Smart Direct; refusing to overwrite it")
	}
	balancers, err := mutableDirectAccessBalancers(routing)
	if err != nil {
		return "", err
	}
	kept := make([]any, 0, len(balancers))
	found := false
	for _, rawBalancer := range balancers {
		balancer, ok := rawBalancer.(map[string]any)
		if ok {
			if tag, _ := balancer["tag"].(string); tag == group.BalancerTag {
				found = true
				continue
			}
		}
		kept = append(kept, rawBalancer)
	}
	if !found {
		return "", fmt.Errorf("the managed failover balancer was removed outside Smart Direct")
	}
	rule := rules[match].(map[string]any)
	delete(rule, "balancerTag")
	rule["outboundTag"] = group.PrimaryOutboundTag
	routing["rules"] = rules
	routing["balancers"] = kept
	root["routing"] = routing
	encoded, err := json.Marshal(root)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func mutableDirectAccessRouting(raw string) (map[string]any, map[string]any, []any, error) {
	var root map[string]any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return nil, nil, nil, fmt.Errorf("invalid Xray template: %w", err)
	}
	routing, ok := root["routing"].(map[string]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("Xray template has no routing section")
	}
	rules, ok := routing["rules"].([]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("Xray routing has no rules array")
	}
	return root, routing, rules, nil
}

func mutableDirectAccessBalancers(routing map[string]any) ([]any, error) {
	raw, exists := routing["balancers"]
	if !exists || raw == nil {
		return []any{}, nil
	}
	balancers, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("Xray routing balancers must be an array")
	}
	return balancers, nil
}
