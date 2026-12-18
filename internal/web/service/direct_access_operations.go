package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/logger"
)

const (
	// directAccessFailoverCooldown makes automatic decisions observable and
	// deliberately paced. The existing two scheduled failures already span this
	// interval, so it prevents a faster caller from bouncing between egresses
	// without extending the normal recovery path.
	directAccessFailoverCooldown = 30 * time.Minute
	directAccessFailoverEventCap = 100
)

// DirectAccessFailoverEventView is a safe operational record for the panel.
// It includes decisions and health reasons, never raw outbound configuration or
// WireGuard credentials.
type DirectAccessFailoverEventView struct {
	ID              int    `json:"id"`
	FailoverGroupID int    `json:"failoverGroupId"`
	Type            string `json:"type"`
	FromOutboundTag string `json:"fromOutboundTag,omitempty"`
	ToOutboundTag   string `json:"toOutboundTag,omitempty"`
	CountryCode     string `json:"countryCode,omitempty"`
	Reason          string `json:"reason,omitempty"`
	CreatedAt       int64  `json:"createdAt"`
}

// DirectAccessFailoverDryRun is the non-mutating answer to "if this primary
// failed now, what already-proven same-location backup could PHOENIX use?".
// The request refreshes normal health evidence but never overrides a balancer,
// saves Xray configuration, changes a route, or records an operational event.
type DirectAccessFailoverDryRun struct {
	FailoverGroupID         int                                   `json:"failoverGroupId"`
	Location                string                                `json:"location"`
	ActiveOutboundTag       string                                `json:"activeOutboundTag"`
	SimulatedFailedOutbound string                                `json:"simulatedFailedOutbound"`
	VerifiedCountryCode     string                                `json:"verifiedCountryCode"`
	WouldFailOver           bool                                  `json:"wouldFailOver"`
	EligibleBackupOutbound  string                                `json:"eligibleBackupOutbound,omitempty"`
	Reason                  string                                `json:"reason"`
	CheckedAt               int64                                 `json:"checkedAt"`
	Candidates              []DirectAccessFailoverDryRunCandidate `json:"candidates"`
}

// DirectAccessFailoverDryRunCandidate describes why a configured tag is or is
// is not currently eligible. Health intentionally has the same safe shape as
// the normal Smart Direct status response.
type DirectAccessFailoverDryRunCandidate struct {
	OutboundTag string              `json:"outboundTag"`
	Eligible    bool                `json:"eligible"`
	Reason      string              `json:"reason,omitempty"`
	Health      *DirectAccessHealth `json:"health,omitempty"`
}

func directAccessFailoverEventView(row model.DirectAccessFailoverEvent) DirectAccessFailoverEventView {
	return DirectAccessFailoverEventView{
		ID:              row.ID,
		FailoverGroupID: row.FailoverGroupID,
		Type:            row.Type,
		FromOutboundTag: row.FromOutboundTag,
		ToOutboundTag:   row.ToOutboundTag,
		CountryCode:     row.CountryCode,
		Reason:          row.Reason,
		CreatedAt:       row.CreatedAt,
	}
}

// UpdateFailoverGroupNotifications changes only whether this explicit group may
// use already-configured administrator channels. It never sends a test message
// or changes a route, balancer, process, WireGuard configuration, firewall, or
// kariz.
func (s *DirectAccessService) UpdateFailoverGroupNotifications(id int, enabled bool) (*DirectAccessFailoverGroupView, error) {
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	group, err := directAccessFailoverGroupByID(id)
	if err != nil {
		return nil, err
	}
	if group.NotifyOnFailover == enabled {
		view, err := directAccessFailoverGroupView(group)
		if err != nil {
			return nil, err
		}
		return &view, nil
	}
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", group.ID).Update("notify_on_failover", enabled).Error; err != nil {
		return nil, err
	}
	group.NotifyOnFailover = enabled
	eventType, reason := "notifications-disabled", "operator disabled delivery to configured administrator channels"
	if enabled {
		eventType, reason = "notifications-enabled", "operator enabled delivery to configured administrator channels"
	}
	s.recordDirectAccessFailoverEvent(group, eventType, "", "", group.VerifiedCountryCode, reason)
	view, err := directAccessFailoverGroupView(group)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

// ListFailoverEvents returns the most recent operational events for one group.
// The bounded list prevents an old, noisy group from creating an unbounded
// panel/API response.
func (s *DirectAccessService) ListFailoverEvents(id, limit int) ([]DirectAccessFailoverEventView, error) {
	if _, err := directAccessFailoverGroupByID(id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > directAccessFailoverEventCap {
		limit = directAccessFailoverEventCap
	}
	var rows []model.DirectAccessFailoverEvent
	if err := database.GetDB().Where("failover_group_id = ?", id).Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	views := make([]DirectAccessFailoverEventView, 0, len(rows))
	for _, row := range rows {
		views = append(views, directAccessFailoverEventView(row))
	}
	return views, nil
}

// DryRunFailover probes an active group's candidates and evaluates a
// hypothetical primary outage. It is strictly diagnostic: no balancer target,
// persisted group state, template, process, WireGuard configuration, firewall
// rule, or kariz process is changed.
func (s *DirectAccessService) DryRunFailover(id int) (*DirectAccessFailoverDryRun, error) {
	directAccessProbeMu.Lock()
	defer directAccessProbeMu.Unlock()
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()

	group, err := directAccessFailoverGroupByID(id)
	if err != nil {
		return nil, err
	}
	if !group.Enabled {
		return nil, fmt.Errorf("activate this same-location failover group before running its dry-run")
	}
	template, _, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	if err := validateActiveDirectAccessFailover(template, group); err != nil {
		return nil, err
	}
	candidates, err := directAccessFailoverCandidates(group)
	if err != nil {
		return nil, err
	}
	if err := s.probeWireGuardTags(template, candidates); err != nil {
		return nil, err
	}
	result, err := buildDirectAccessFailoverDryRun(group, directAccessHealthSnapshot(), time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func buildDirectAccessFailoverDryRun(group model.DirectAccessFailoverGroup, health map[string]DirectAccessHealth, checkedAt int64) (DirectAccessFailoverDryRun, error) {
	candidates, err := directAccessFailoverCandidates(group)
	if err != nil {
		return DirectAccessFailoverDryRun{}, err
	}
	country := strings.ToUpper(strings.TrimSpace(group.VerifiedCountryCode))
	if country == "" {
		return DirectAccessFailoverDryRun{}, fmt.Errorf("this group has no verified country; deactivate and activate it again after reviewing health evidence")
	}
	result := DirectAccessFailoverDryRun{
		FailoverGroupID:         group.ID,
		Location:                group.Location,
		ActiveOutboundTag:       group.ActiveOutboundTag,
		SimulatedFailedOutbound: group.PrimaryOutboundTag,
		VerifiedCountryCode:     country,
		CheckedAt:               checkedAt,
		Candidates:              make([]DirectAccessFailoverDryRunCandidate, 0, len(candidates)),
	}
	for _, tag := range candidates {
		candidate := DirectAccessFailoverDryRunCandidate{OutboundTag: tag}
		if observed, ok := health[tag]; ok {
			observedCopy := observed
			candidate.Health = &observedCopy
		}
		switch {
		case tag == group.PrimaryOutboundTag:
			candidate.Reason = "simulated unavailable primary"
		case candidate.Health == nil:
			candidate.Reason = "no current health result"
		case !candidate.Health.Success:
			candidate.Reason = nonEmpty(strings.TrimSpace(candidate.Health.Error), "health check failed")
		case strings.TrimSpace(candidate.Health.EgressIP) == "":
			candidate.Reason = "no egress IP evidence"
		case strings.ToUpper(strings.TrimSpace(candidate.Health.CountryCode)) != country:
			candidate.Reason = "country does not match the verified location"
		default:
			candidate.Eligible = true
			candidate.Reason = "healthy with current same-country egress evidence"
		}
		result.Candidates = append(result.Candidates, candidate)
	}
	result.EligibleBackupOutbound = selectHealthySameLocationBackup(candidates, group.PrimaryOutboundTag, health, country)
	result.WouldFailOver = result.EligibleBackupOutbound != ""
	if result.WouldFailOver {
		result.Reason = fmt.Sprintf("if the primary were unavailable now, %q is the lowest-delay eligible same-location backup", result.EligibleBackupOutbound)
	} else {
		result.Reason = "no currently healthy backup has both egress-IP evidence and the verified location country"
	}
	return result, nil
}

// ReturnFailoverGroupToPrimary explicitly moves an active group back to its
// original primary. It re-probes the primary and requires fresh, same-country
// evidence before touching the running balancer. It never changes the Xray
// template, WireGuard configuration, firewall, or kariz.
func (s *DirectAccessService) ReturnFailoverGroupToPrimary(id int) (*DirectAccessFailoverGroupView, error) {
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
	if strings.TrimSpace(group.ActiveOutboundTag) == group.PrimaryOutboundTag {
		return nil, fmt.Errorf("this same-location failover group already uses its primary egress")
	}
	if !s.xrayService.IsXrayRunning() {
		return nil, fmt.Errorf("Xray must be running before returning a group to its primary egress")
	}
	template, _, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	if err := validateActiveDirectAccessFailover(template, group); err != nil {
		return nil, err
	}
	if err := s.probeWireGuardTags(template, []string{group.PrimaryOutboundTag}); err != nil {
		return nil, err
	}
	country, err := provenDirectAccessGroupCountry([]string{group.PrimaryOutboundTag}, directAccessHealthSnapshot(), group.VerifiedCountryCode)
	if err != nil {
		return nil, fmt.Errorf("primary egress cannot yet be restored safely: %w", err)
	}
	from := group.ActiveOutboundTag
	if err := s.xrayService.OverrideBalancer(group.BalancerTag, group.PrimaryOutboundTag); err != nil {
		return nil, fmt.Errorf("return managed balancer to its primary egress: %w", err)
	}
	now := time.Now().UnixMilli()
	updates := map[string]any{
		"active_outbound_tag":  group.PrimaryOutboundTag,
		"consecutive_failures": 0,
		"cooldown_until":       0,
		"last_health_check_at": now,
		"last_failover_at":     now,
		"last_error":           "",
	}
	if err := database.GetDB().Model(&model.DirectAccessFailoverGroup{}).Where("id = ?", group.ID).Updates(updates).Error; err != nil {
		if restoreErr := s.xrayService.OverrideBalancer(group.BalancerTag, from); restoreErr != nil {
			logger.Errorf("smart direct: restore running balancer after primary-return persistence failure: %v", restoreErr)
		}
		return nil, err
	}
	group.ActiveOutboundTag = group.PrimaryOutboundTag
	group.ConsecutiveFailures = 0
	group.CooldownUntil = 0
	group.LastHealthCheckAt = now
	group.LastFailoverAt = now
	group.LastError = ""
	s.recordDirectAccessFailoverEvent(group, "manual-return-primary", from, group.PrimaryOutboundTag, country, "superadmin explicitly returned the group after fresh same-country primary evidence")
	s.recordDirectAccessFailoverAudit("RETURN_DIRECT_ACCESS_PRIMARY", group, from, group.PrimaryOutboundTag)
	go s.notifyDirectAccessFailover(group, from, group.PrimaryOutboundTag, country, false)
	view, err := directAccessFailoverGroupView(group)
	if err != nil {
		return nil, err
	}
	return &view, nil
}

func (s *DirectAccessService) recordDirectAccessFailoverEvent(group model.DirectAccessFailoverGroup, eventType, from, to, country, reason string) {
	eventType = strings.TrimSpace(eventType)
	if group.ID < 1 || eventType == "" {
		return
	}
	if len(reason) > 512 {
		reason = reason[:512]
	}
	if err := database.GetDB().Create(&model.DirectAccessFailoverEvent{
		FailoverGroupID: group.ID,
		Type:            eventType,
		FromOutboundTag: strings.TrimSpace(from),
		ToOutboundTag:   strings.TrimSpace(to),
		CountryCode:     strings.ToUpper(strings.TrimSpace(country)),
		Reason:          strings.TrimSpace(reason),
	}).Error; err != nil {
		logger.Errorf("smart direct: record failover event: %v", err)
	}
}

// recordDirectAccessFailoverCondition emits one timeline entry when a group's
// persisted operational condition changes. Repeated scheduled probes with the
// same error remain visible in LastHealthCheckAt without flooding the history.
func (s *DirectAccessService) recordDirectAccessFailoverCondition(group model.DirectAccessFailoverGroup, eventType, from, to, reason string) {
	reason = truncateDirectAccessFailoverError(reason)
	if reason == "" || reason == strings.TrimSpace(group.LastError) {
		return
	}
	s.recordDirectAccessFailoverEvent(group, eventType, from, to, group.VerifiedCountryCode, reason)
}

func directAccessFailoverCooldownActive(group model.DirectAccessFailoverGroup, now int64) bool {
	return group.CooldownUntil > now
}

func (s *DirectAccessService) notifyDirectAccessFailover(group model.DirectAccessFailoverGroup, from, to, country string, automatic bool) {
	if !group.NotifyOnFailover {
		return
	}
	event := "Manual safe return"
	discordTitle := "✅ Smart Direct returned to primary"
	discordColor := discordColorSuccess
	if automatic {
		event = "Automatic same-location failover"
		discordTitle = "⚠️ Smart Direct failover triggered"
		discordColor = discordColorWarn
	}
	fields := []DiscordEmbedField{
		{Name: "Location", Value: nonEmpty(strings.TrimSpace(group.Location), "-"), Inline: true},
		{Name: "Inbound", Value: nonEmpty(strings.TrimSpace(group.InboundTag), "-"), Inline: true},
		{Name: "Country", Value: nonEmpty(strings.ToUpper(strings.TrimSpace(country)), "-"), Inline: true},
		{Name: "Route", Value: fmt.Sprintf("`%s` → `%s`", nonEmpty(strings.TrimSpace(from), "-"), nonEmpty(strings.TrimSpace(to), "-")), Inline: false},
	}
	if s.discordService.IsEnabled() {
		if err := s.discordService.SendEmbed(DiscordEmbed{
			Title:       discordTitle,
			Description: event + ". No WireGuard, firewall, template, or kariz configuration was changed.",
			Color:       discordColor,
			Fields:      fields,
		}); err != nil {
			logger.Warningf("smart direct: Discord notification failed: %v", err)
		}
	}

	tgEnabled, _ := s.settingService.GetTgbotEnabled()
	tgToken, _ := s.settingService.GetTgBotToken()
	tgChats, _ := s.settingService.GetTgBotChatId()
	if !tgEnabled || strings.TrimSpace(tgToken) == "" || strings.TrimSpace(tgChats) == "" {
		return
	}
	message := fmt.Sprintf("🔁 PHOENIX Smart Direct\nEvent: %s\nLocation: %s\nInbound: %s\nRoute: %s -> %s\nVerified country: %s\nNo WireGuard, firewall, template, or kariz configuration changed.",
		event,
		nonEmpty(strings.TrimSpace(group.Location), "-"),
		nonEmpty(strings.TrimSpace(group.InboundTag), "-"),
		nonEmpty(strings.TrimSpace(from), "-"),
		nonEmpty(strings.TrimSpace(to), "-"),
		nonEmpty(strings.ToUpper(strings.TrimSpace(country)), "-"),
	)
	client := newTelegramNotificationHTTPClient()
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", strings.TrimSpace(tgToken))
	for _, rawChat := range strings.Split(tgChats, ",") {
		chatID := strings.TrimSpace(rawChat)
		if chatID == "" {
			continue
		}
		if _, err := strconv.ParseInt(chatID, 10, 64); err != nil {
			logger.Warningf("smart direct: ignoring invalid Telegram chat ID: %v", err)
			continue
		}
		body, err := json.Marshal(map[string]any{"chat_id": chatID, "text": message})
		if err != nil {
			continue
		}
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			logger.Warningf("smart direct: Telegram notification failed: %v", err)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			logger.Warningf("smart direct: Telegram notification returned HTTP %d", resp.StatusCode)
		}
	}
}
