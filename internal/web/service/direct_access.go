package service

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/web/service/outbound"

	"gorm.io/gorm"
)

const (
	// directAccessProbeInterval keeps the automatic health signal useful without
	// turning a panel with many WireGuard egresses into a continuous probe load.
	// A manual refresh is available in the panel whenever an operator needs an
	// immediate answer.
	directAccessProbeInterval  = 15 * time.Minute
	directAccessProbeBatch     = 16
	directAccessDefaultTestURL = "https://www.google.com/generate_204"
)

// DirectAccessHealth is the last non-invasive validation of one configured
// WireGuard egress. It contains no WireGuard keys, peer details, user traffic,
// or destination history.
type DirectAccessHealth struct {
	CheckedAt   int64  `json:"checkedAt"`
	Success     bool   `json:"success"`
	Delay       int64  `json:"delay,omitempty"`
	HTTPStatus  int    `json:"httpStatus,omitempty"`
	EgressIP    string `json:"egressIp,omitempty"`
	CountryCode string `json:"countryCode,omitempty"`
	Error       string `json:"error,omitempty"`
}

// DirectAccessRoute describes the default Xray route selected for a local
// inbound. Conditional rules are reported, but never rewritten by this
// feature. The service intentionally does not infer a country from a tag: the
// inbound remark remains the operator-owned location label.
type DirectAccessRoute struct {
	Kind                    string `json:"kind"`
	OutboundTag             string `json:"outboundTag,omitempty"`
	OutboundProtocol        string `json:"outboundProtocol,omitempty"`
	BalancerTag             string `json:"balancerTag,omitempty"`
	RuleIndex               int    `json:"ruleIndex,omitempty"`
	ConditionalRuleCount    int    `json:"conditionalRuleCount,omitempty"`
	UsesWireGuard           bool   `json:"usesWireGuard"`
	HasSameLocationFailover bool   `json:"hasSameLocationFailover"`
}

// DirectAccessLocation is a read-only projection of an inbound that has an
// egress route. It deliberately omits all connection credentials and raw
// outbound settings.
type DirectAccessLocation struct {
	InboundID  int                 `json:"inboundId"`
	InboundTag string              `json:"inboundTag"`
	Label      string              `json:"label"`
	Protocol   model.Protocol      `json:"protocol"`
	Enabled    bool                `json:"enabled"`
	Route      DirectAccessRoute   `json:"route"`
	Health     *DirectAccessHealth `json:"health,omitempty"`
}

// DirectAccessSummary gives the UI a safe answer for an automatic setup: it
// can identify each configured WireGuard location and its health, but never
// changes routing or silently moves a user between geographic locations.
type DirectAccessSummary struct {
	LocalInbounds        int   `json:"localInbounds"`
	RoutedInbounds       int   `json:"routedInbounds"`
	WireGuardLocations   int   `json:"wireGuardLocations"`
	HealthyLocations     int   `json:"healthyLocations"`
	UnhealthyLocations   int   `json:"unhealthyLocations"`
	ActiveFailoverGroups int   `json:"activeFailoverGroups"`
	LastAutomaticCheck   int64 `json:"lastAutomaticCheck,omitempty"`
	AutomaticIntervalSec int64 `json:"automaticIntervalSec"`
}

// DirectAccessStatus is the data returned by the Smart Direct panel. Discovery
// remains read-only by default. A separate recently-authenticated activation
// may create one reversible, explicitly reviewed same-location balancer; normal
// health checks and later automatic switches never alter WireGuard, firewall,
// kariz, or Xray route configuration.
type DirectAccessStatus struct {
	Summary           DirectAccessSummary             `json:"summary"`
	Locations         []DirectAccessLocation          `json:"locations"`
	WireGuardEgresses []DirectAccessEgress            `json:"wireGuardEgresses"`
	FailoverGroups    []DirectAccessFailoverGroupView `json:"failoverGroups"`
}

// DirectAccessEgress exposes only the tag and health evidence needed to build
// an explicit same-location backup group. Raw outbound settings stay private.
type DirectAccessEgress struct {
	Tag    string              `json:"tag"`
	Health *DirectAccessHealth `json:"health,omitempty"`
}

type directAccessTemplate struct {
	Outbounds []map[string]any `json:"outbounds"`
	Routing   struct {
		Rules []map[string]any `json:"rules"`
	} `json:"routing"`
}

type directAccessInbound struct {
	Id       int
	Remark   string
	Enable   bool
	Protocol model.Protocol
	Tag      string
}

type directAccessRuntimeState struct {
	sync.RWMutex
	lastScheduledCheck time.Time
	healthByOutbound   map[string]DirectAccessHealth
}

var (
	smartDirectState = directAccessRuntimeState{
		healthByOutbound: make(map[string]DirectAccessHealth),
	}
	// A temporary Xray health test is intentionally serialised. Besides keeping
	// small VPSes quiet, this prevents a scheduled check from overwriting a
	// manual check with the outbound tester's "already running" result.
	directAccessProbeMu sync.Mutex
)

// DirectAccessService discovers existing local inbound -> WireGuard mappings
// from the live panel configuration. Discovery and health checks do not create,
// alter, restart, or delete inbounds, outbound routes, WireGuard
// configurations, firewall rules, or external processes. A separate explicit
// activation method has a narrowly scoped, reversible route transition for a
// proven same-location failover group.
type DirectAccessService struct {
	settingService     SettingService
	xraySettingService XraySettingService
	xrayService        XrayService
	outboundService    outbound.OutboundService
	auditLogService    AuditLogService
	discordService     DiscordService
}

// Status returns the current, read-only mapping together with cached health
// results from the automatic scheduler or a manual check.
func (s *DirectAccessService) Status() (*DirectAccessStatus, error) {
	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	groups, err := s.loadFailoverGroups()
	if err != nil {
		return nil, err
	}
	return buildDirectAccessStatusWithGroups(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck(), groups)
}

// CheckNow validates every configured WireGuard egress for a manual health
// refresh. Tests use a temporary Xray process and noKernelTun=true, so an
// existing production WireGuard outbound is neither rewritten nor attached to
// a kernel interface. No user connection is touched.
func (s *DirectAccessService) CheckNow() (*DirectAccessStatus, error) {
	directAccessProbeMu.Lock()
	defer directAccessProbeMu.Unlock()

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	groups, err := s.loadFailoverGroups()
	if err != nil {
		return nil, err
	}
	status, err := buildDirectAccessStatusWithGroups(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck(), groups)
	if err != nil {
		return nil, err
	}
	// A manual check is also the evidence refresh behind guided setup. Include
	// every configured WireGuard egress (not only currently routed ones) so an
	// unused but healthy same-country route can be suggested as a backup. This
	// remains a bounded-batch temporary Xray probe and changes no configuration.
	manualTags := append(directAccessProbeTags(status.Locations, groups, true), directAccessConfiguredWireGuardTags(template)...)
	if err := s.probeWireGuardTags(template, manualTags); err != nil {
		return nil, err
	}
	return s.Status()
}

// RunScheduledIfDue refreshes health on a bounded cadence. For a group an
// administrator explicitly activated, two failed scheduled probes may switch
// only that group's running Xray balancer to a recently proven same-location
// backup. It never changes WireGuard settings, firewall rules, kariz, or an
// inbound's configured route after activation.
func (s *DirectAccessService) RunScheduledIfDue() {
	if !directAccessProbeMu.TryLock() {
		return
	}
	defer directAccessProbeMu.Unlock()

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		logger.Warningf("smart direct: load configuration: %v", err)
		return
	}
	groups, err := s.loadFailoverGroups()
	if err != nil {
		logger.Warningf("smart direct: load failover groups: %v", err)
		return
	}
	directAccessFailoverMu.Lock()
	defer directAccessFailoverMu.Unlock()
	// A core restart clears runtime balancer overrides. Reasserting a persisted
	// active choice is harmless and keeps the explicit group deterministic; it
	// never writes the template or restarts a process.
	s.restoreDirectAccessFailoverOverrides(template, groups)

	smartDirectState.Lock()
	if !smartDirectState.lastScheduledCheck.IsZero() && time.Since(smartDirectState.lastScheduledCheck) < directAccessProbeInterval {
		smartDirectState.Unlock()
		return
	}
	// Reserve this cycle before probing. A slow or unavailable destination must
	// not let overlapping cron ticks start additional temporary Xray processes.
	smartDirectState.lastScheduledCheck = time.Now()
	smartDirectState.Unlock()

	status, err := buildDirectAccessStatusWithGroups(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck(), groups)
	if err != nil {
		logger.Warningf("smart direct: build status: %v", err)
		return
	}
	if err := s.probeWireGuardTags(template, directAccessProbeTags(status.Locations, groups, false)); err != nil {
		logger.Warningf("smart direct: health check: %v", err)
		return
	}
	s.reconcileDirectAccessFailovers(template, groups, directAccessHealthSnapshot())
}

func (s *DirectAccessService) loadConfiguration() (directAccessTemplate, []directAccessInbound, error) {
	var template directAccessTemplate
	raw, err := s.settingService.GetXrayConfigTemplate()
	if err != nil {
		return template, nil, err
	}
	raw = UnwrapXrayTemplateConfig(raw)
	if strings.TrimSpace(raw) == "" {
		raw = `{}`
	}
	if err := json.Unmarshal([]byte(raw), &template); err != nil {
		return template, nil, fmt.Errorf("invalid Xray template: %w", err)
	}
	if template.Outbounds == nil {
		template.Outbounds = []map[string]any{}
	}
	if template.Routing.Rules == nil {
		template.Routing.Rules = []map[string]any{}
	}

	var inbounds []directAccessInbound
	err = database.GetDB().Model(&model.Inbound{}).
		Select("id", "remark", "enable", "protocol", "tag").
		Where("node_id IS NULL").
		Order("id ASC").
		Find(&inbounds).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return template, nil, err
	}
	return template, inbounds, nil
}

func buildDirectAccessStatus(template directAccessTemplate, inbounds []directAccessInbound, healthByOutbound map[string]DirectAccessHealth, lastAutomaticCheck time.Time) (*DirectAccessStatus, error) {
	outboundsByTag := make(map[string]map[string]any, len(template.Outbounds))
	for _, item := range template.Outbounds {
		tag, _ := item["tag"].(string)
		if tag != "" {
			outboundsByTag[tag] = item
		}
	}

	status := &DirectAccessStatus{
		Locations: make([]DirectAccessLocation, 0, len(inbounds)),
		Summary: DirectAccessSummary{
			LocalInbounds:        len(inbounds),
			AutomaticIntervalSec: int64(directAccessProbeInterval / time.Second),
		},
	}
	if !lastAutomaticCheck.IsZero() {
		status.Summary.LastAutomaticCheck = lastAutomaticCheck.UnixMilli()
	}

	for _, inbound := range inbounds {
		route := resolveDirectAccessRoute(template.Routing.Rules, inbound.Tag, outboundsByTag)
		if route.Kind != "unrouted" {
			status.Summary.RoutedInbounds++
		}
		if !route.UsesWireGuard {
			continue
		}

		location := DirectAccessLocation{
			InboundID:  inbound.Id,
			InboundTag: inbound.Tag,
			Label:      directAccessLabel(inbound),
			Protocol:   inbound.Protocol,
			Enabled:    inbound.Enable,
			Route:      route,
		}
		if health, ok := healthByOutbound[route.OutboundTag]; ok {
			healthCopy := health
			location.Health = &healthCopy
			if health.Success {
				status.Summary.HealthyLocations++
			} else {
				status.Summary.UnhealthyLocations++
			}
		}
		status.Locations = append(status.Locations, location)
		status.Summary.WireGuardLocations++
	}
	return status, nil
}

// buildDirectAccessStatusWithGroups augments the conservative discovery view
// with explicit fallback groups. A managed group is represented as a WireGuard
// location even though its routing rule now points at a generated balancer;
// this keeps the original logical location visible without exposing secrets.
func buildDirectAccessStatusWithGroups(template directAccessTemplate, inbounds []directAccessInbound, healthByOutbound map[string]DirectAccessHealth, lastAutomaticCheck time.Time, groups []model.DirectAccessFailoverGroup) (*DirectAccessStatus, error) {
	status, err := buildDirectAccessStatus(template, inbounds, healthByOutbound, lastAutomaticCheck)
	if err != nil {
		return nil, err
	}

	views := make([]DirectAccessFailoverGroupView, 0, len(groups))
	groupsByInbound := make(map[string]model.DirectAccessFailoverGroup, len(groups))
	for _, group := range groups {
		view, err := directAccessFailoverGroupView(group)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
		groupsByInbound[group.InboundTag] = group
		if group.Enabled {
			status.Summary.ActiveFailoverGroups++
		}
	}
	status.FailoverGroups = views

	// Make all configured WireGuard egresses available for an administrator to
	// choose as an explicit backup. Only the tag and cached health are exposed.
	for _, outboundConfig := range template.Outbounds {
		tag, _ := outboundConfig["tag"].(string)
		protocol, _ := outboundConfig["protocol"].(string)
		if tag == "" || protocol != "wireguard" {
			continue
		}
		egress := DirectAccessEgress{Tag: tag}
		if health, ok := healthByOutbound[tag]; ok {
			healthCopy := health
			egress.Health = &healthCopy
		}
		status.WireGuardEgresses = append(status.WireGuardEgresses, egress)
	}

	// The base discovery intentionally excludes balancer routes. Add only a
	// group whose exact generated balancer is still present for an enabled local
	// inbound; a manually altered config is never interpreted as managed.
	inboundByTag := make(map[string]directAccessInbound, len(inbounds))
	for _, inbound := range inbounds {
		inboundByTag[inbound.Tag] = inbound
	}
	outboundsByTag := directAccessOutboundsByTag(template)
	for inboundTag, group := range groupsByInbound {
		if !group.Enabled {
			continue
		}
		inbound, ok := inboundByTag[inboundTag]
		if !ok {
			continue
		}
		route := resolveDirectAccessRoute(template.Routing.Rules, inboundTag, outboundsByTag)
		if route.Kind != "balancer" || route.BalancerTag != group.BalancerTag {
			continue
		}
		route.Kind = "managed-failover"
		route.OutboundTag = group.ActiveOutboundTag
		route.OutboundProtocol = "wireguard"
		route.UsesWireGuard = true
		route.HasSameLocationFailover = true
		location := DirectAccessLocation{
			InboundID:  inbound.Id,
			InboundTag: inbound.Tag,
			Label:      directAccessLabel(inbound),
			Protocol:   inbound.Protocol,
			Enabled:    inbound.Enable,
			Route:      route,
		}
		if health, ok := healthByOutbound[group.ActiveOutboundTag]; ok {
			healthCopy := health
			location.Health = &healthCopy
			if health.Success {
				status.Summary.HealthyLocations++
			} else {
				status.Summary.UnhealthyLocations++
			}
		}
		status.Locations = append(status.Locations, location)
		status.Summary.WireGuardLocations++
	}
	return status, nil
}

func directAccessLabel(inbound directAccessInbound) string {
	if remark := strings.TrimSpace(inbound.Remark); remark != "" {
		return remark
	}
	return inbound.Tag
}

func resolveDirectAccessRoute(rules []map[string]any, inboundTag string, outboundsByTag map[string]map[string]any) DirectAccessRoute {
	if inboundTag == "" {
		return DirectAccessRoute{Kind: "unrouted"}
	}

	conditionalCount := 0
	var firstConditional DirectAccessRoute
	for i, rule := range rules {
		if !directAccessRuleContainsInbound(rule, inboundTag) {
			continue
		}
		candidate := directAccessRuleRoute(rule, i, outboundsByTag)
		if directAccessRuleIsConditional(rule) {
			conditionalCount++
			if firstConditional.Kind == "" {
				firstConditional = candidate
			}
			continue
		}
		candidate.ConditionalRuleCount = conditionalCount
		return candidate
	}
	if firstConditional.Kind != "" {
		firstConditional.Kind = "conditional"
		firstConditional.ConditionalRuleCount = conditionalCount
		return firstConditional
	}
	return DirectAccessRoute{Kind: "unrouted"}
}

func directAccessRuleRoute(rule map[string]any, index int, outboundsByTag map[string]map[string]any) DirectAccessRoute {
	outboundTag, _ := rule["outboundTag"].(string)
	if outboundTag == "" {
		if balancerTag, _ := rule["balancerTag"].(string); balancerTag != "" {
			return DirectAccessRoute{Kind: "balancer", BalancerTag: balancerTag, RuleIndex: index}
		}
		return DirectAccessRoute{Kind: "unrouted", RuleIndex: index}
	}
	outboundConfig := outboundsByTag[outboundTag]
	protocol, _ := outboundConfig["protocol"].(string)
	return DirectAccessRoute{
		Kind:             "fixed",
		OutboundTag:      outboundTag,
		OutboundProtocol: protocol,
		RuleIndex:        index,
		UsesWireGuard:    protocol == "wireguard",
		// One outbound tag has no safe, semantically-known backup. Keeping this
		// false prevents accidental cross-location failover based on names alone.
		HasSameLocationFailover: false,
	}
}

func directAccessRuleContainsInbound(rule map[string]any, inboundTag string) bool {
	raw, ok := rule["inboundTag"]
	if !ok {
		return false
	}
	switch tags := raw.(type) {
	case string:
		return tags == inboundTag
	case []any:
		for _, tag := range tags {
			if tagString, _ := tag.(string); tagString == inboundTag {
				return true
			}
		}
	case []string:
		return slices.Contains(tags, inboundTag)
	}
	return false
}

func directAccessRuleIsConditional(rule map[string]any) bool {
	for key, value := range rule {
		switch key {
		case "type", "inboundTag", "outboundTag", "balancerTag", "ruleTag":
			continue
		}
		if value != nil {
			return true
		}
	}
	return false
}

func (s *DirectAccessService) probeWireGuardLocations(template directAccessTemplate, locations []DirectAccessLocation) error {
	return s.probeWireGuardTags(template, directAccessProbeTags(locations, nil, false))
}

// directAccessProbeTags produces a de-duplicated, bounded set of configured
// WireGuard tags. Scheduled checks include only activated groups; manual
// checks also collect staged backups so an operator can see the evidence needed
// before opting in to a route change.
func directAccessProbeTags(locations []DirectAccessLocation, groups []model.DirectAccessFailoverGroup, includeStaged bool) []string {
	seen := make(map[string]struct{})
	tags := make([]string, 0, len(locations)+len(groups)*2)
	add := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			return
		}
		if _, exists := seen[tag]; exists {
			return
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	for _, location := range locations {
		if location.Enabled && location.Route.UsesWireGuard {
			add(location.Route.OutboundTag)
		}
	}
	for _, group := range groups {
		if !group.Enabled && !includeStaged {
			continue
		}
		candidates, err := directAccessFailoverCandidates(group)
		if err != nil {
			continue
		}
		for _, tag := range candidates {
			add(tag)
		}
	}
	return tags
}

// directAccessConfiguredWireGuardTags returns every configured WireGuard tag
// for an explicit manual evidence refresh. Unlike scheduled checks it may
// include an unused outbound, because guided setup needs to evaluate whether
// that outbound is a proven same-country backup before an operator stages it.
func directAccessConfiguredWireGuardTags(template directAccessTemplate) []string {
	seen := make(map[string]struct{})
	tags := make([]string, 0, len(template.Outbounds))
	for _, outboundConfig := range template.Outbounds {
		tag, _ := outboundConfig["tag"].(string)
		protocol, _ := outboundConfig["protocol"].(string)
		tag = strings.TrimSpace(tag)
		if tag == "" || protocol != "wireguard" {
			continue
		}
		if _, exists := seen[tag]; exists {
			continue
		}
		seen[tag] = struct{}{}
		tags = append(tags, tag)
	}
	return tags
}

func (s *DirectAccessService) probeWireGuardTags(template directAccessTemplate, tags []string) error {
	byTag := make(map[string]map[string]any)
	for _, outboundConfig := range template.Outbounds {
		tag, _ := outboundConfig["tag"].(string)
		protocol, _ := outboundConfig["protocol"].(string)
		if tag != "" && protocol == "wireguard" {
			byTag[tag] = outboundConfig
		}
	}
	wantedTags := make([]string, 0, len(tags))
	for _, tag := range tags {
		if byTag[tag] != nil && !slices.Contains(wantedTags, tag) {
			wantedTags = append(wantedTags, tag)
		}
	}
	if len(wantedTags) == 0 {
		return nil
	}

	testURL, err := s.settingService.GetXrayOutboundTestUrl()
	if err != nil || strings.TrimSpace(testURL) == "" {
		testURL = directAccessDefaultTestURL
	}
	testURL, err = SanitizePublicHTTPURL(testURL, false)
	if err != nil {
		return fmt.Errorf("validate outbound test URL: %w", err)
	}
	allOutboundsJSON, err := json.Marshal(template.Outbounds)
	if err != nil {
		return err
	}

	for start := 0; start < len(wantedTags); start += directAccessProbeBatch {
		end := min(start+directAccessProbeBatch, len(wantedTags))
		batch := make([]map[string]any, 0, end-start)
		for _, tag := range wantedTags[start:end] {
			batch = append(batch, byTag[tag])
		}
		batchJSON, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		results, err := s.outboundService.TestOutbounds(string(batchJSON), testURL, string(allOutboundsJSON), "http")
		if err != nil {
			return err
		}
		for _, result := range results {
			if result == nil || result.Tag == "" {
				continue
			}
			recordDirectAccessHealth(result.Tag, healthFromOutboundResult(*result))
		}
	}
	return nil
}

func healthFromOutboundResult(result outbound.TestOutboundResult) DirectAccessHealth {
	return DirectAccessHealth{
		CheckedAt:   time.Now().UnixMilli(),
		Success:     result.Success,
		Delay:       result.Delay,
		HTTPStatus:  result.HTTPStatus,
		EgressIP:    result.EgressIP,
		CountryCode: result.CountryCode,
		Error:       result.Error,
	}
}

func recordDirectAccessHealth(tag string, health DirectAccessHealth) {
	if tag == "" {
		return
	}
	smartDirectState.Lock()
	defer smartDirectState.Unlock()
	smartDirectState.healthByOutbound[tag] = health
}

func directAccessHealthSnapshot() map[string]DirectAccessHealth {
	smartDirectState.RLock()
	defer smartDirectState.RUnlock()
	result := make(map[string]DirectAccessHealth, len(smartDirectState.healthByOutbound))
	for tag, health := range smartDirectState.healthByOutbound {
		result[tag] = health
	}
	return result
}

func directAccessLastScheduledCheck() time.Time {
	smartDirectState.RLock()
	defer smartDirectState.RUnlock()
	return smartDirectState.lastScheduledCheck
}
