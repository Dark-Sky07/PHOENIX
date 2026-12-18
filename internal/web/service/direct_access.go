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
	LastAutomaticCheck   int64 `json:"lastAutomaticCheck,omitempty"`
	AutomaticIntervalSec int64 `json:"automaticIntervalSec"`
}

// DirectAccessStatus is the data returned by the Smart Direct panel. The
// feature is observability-only in this phase: it does not persist settings,
// alter Xray rules, restart any service, or interact with kariz.
type DirectAccessStatus struct {
	Summary   DirectAccessSummary    `json:"summary"`
	Locations []DirectAccessLocation `json:"locations"`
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
// from the live panel configuration. It does not create, alter, restart, or
// delete inbounds, outbound routes, WireGuard configurations, firewall rules,
// or external processes.
type DirectAccessService struct {
	settingService  SettingService
	outboundService outbound.OutboundService
}

// Status returns the current, read-only mapping together with cached health
// results from the automatic scheduler or a manual check.
func (s *DirectAccessService) Status() (*DirectAccessStatus, error) {
	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	return buildDirectAccessStatus(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck())
}

// CheckNow validates every unique WireGuard egress currently selected as the
// default route of a local inbound. Tests use a temporary Xray process and
// noKernelTun=true, so an existing production WireGuard outbound is neither
// rewritten nor attached to a kernel interface. No user connection is touched.
func (s *DirectAccessService) CheckNow() (*DirectAccessStatus, error) {
	directAccessProbeMu.Lock()
	defer directAccessProbeMu.Unlock()

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		return nil, err
	}
	status, err := buildDirectAccessStatus(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck())
	if err != nil {
		return nil, err
	}
	if err := s.probeWireGuardLocations(template, status.Locations); err != nil {
		return nil, err
	}
	return s.Status()
}

// RunScheduledIfDue refreshes health passively on a bounded cadence. It is
// called by a cron job and is intentionally mutation-free: a failed probe only
// changes this process's health cache, never an Xray routing rule.
func (s *DirectAccessService) RunScheduledIfDue() {
	if !directAccessProbeMu.TryLock() {
		return
	}
	defer directAccessProbeMu.Unlock()

	smartDirectState.Lock()
	if !smartDirectState.lastScheduledCheck.IsZero() && time.Since(smartDirectState.lastScheduledCheck) < directAccessProbeInterval {
		smartDirectState.Unlock()
		return
	}
	// Reserve this cycle before probing. A slow or unavailable destination must
	// not let overlapping cron ticks start additional temporary Xray processes.
	smartDirectState.lastScheduledCheck = time.Now()
	smartDirectState.Unlock()

	template, inbounds, err := s.loadConfiguration()
	if err != nil {
		logger.Warningf("smart direct: load configuration: %v", err)
		return
	}
	status, err := buildDirectAccessStatus(template, inbounds, directAccessHealthSnapshot(), directAccessLastScheduledCheck())
	if err != nil {
		logger.Warningf("smart direct: build status: %v", err)
		return
	}
	if err := s.probeWireGuardLocations(template, status.Locations); err != nil {
		logger.Warningf("smart direct: health check: %v", err)
	}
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
			return DirectAccessRoute{Kind: "balancer", RuleIndex: index}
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
	byTag := make(map[string]map[string]any)
	for _, outboundConfig := range template.Outbounds {
		tag, _ := outboundConfig["tag"].(string)
		protocol, _ := outboundConfig["protocol"].(string)
		if tag != "" && protocol == "wireguard" {
			byTag[tag] = outboundConfig
		}
	}
	wantedTags := make([]string, 0, len(locations))
	for _, location := range locations {
		if !location.Enabled {
			continue
		}
		tag := location.Route.OutboundTag
		if tag == "" || byTag[tag] == nil || slices.Contains(wantedTags, tag) {
			continue
		}
		wantedTags = append(wantedTags, tag)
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
