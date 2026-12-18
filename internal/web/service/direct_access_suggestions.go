package service

import (
	"sort"
	"strings"
	"time"
)

const directAccessSuggestionEvidenceMaxAge = 30 * time.Minute

// DirectAccessFailoverSuggestion is a read-only, evidence-based setup hint for
// one local fixed WireGuard route. A suggestion never creates a group or
// changes traffic. The displayed location is the inbound's existing
// operator-owned label; PHOENIX never derives a location from an outbound tag.
type DirectAccessFailoverSuggestion struct {
	InboundTag          string                                    `json:"inboundTag"`
	Location            string                                    `json:"location"`
	PrimaryOutboundTag  string                                    `json:"primaryOutboundTag"`
	CountryCode         string                                    `json:"countryCode,omitempty"`
	PrimaryHealth       *DirectAccessHealth                       `json:"primaryHealth,omitempty"`
	Candidates          []DirectAccessFailoverSuggestionCandidate `json:"candidates"`
	EligibleBackupCount int                                       `json:"eligibleBackupCount"`
	State               string                                    `json:"state"`
	Reason              string                                    `json:"reason"`
}

// DirectAccessFailoverSuggestionCandidate is an already-proven, currently
// same-country WireGuard egress. Health contains only safe probe evidence,
// never WireGuard settings or credentials.
type DirectAccessFailoverSuggestionCandidate struct {
	OutboundTag string             `json:"outboundTag"`
	Health      DirectAccessHealth `json:"health"`
}

// ListFailoverSuggestions produces a conservative guided-setup view from the
// current Smart Direct health cache. It does not run probes, create groups,
// edit Xray, alter routes, restart any process, change WireGuard/firewall, or
// touch kariz. The wizard explicitly stages a selected suggestion later, and
// activation remains a separate proof-gated superadmin operation.
func (s *DirectAccessService) ListFailoverSuggestions() ([]DirectAccessFailoverSuggestion, error) {
	status, err := s.Status()
	if err != nil {
		return nil, err
	}
	return buildDirectAccessFailoverSuggestions(status, time.Now().UnixMilli()), nil
}

func buildDirectAccessFailoverSuggestions(status *DirectAccessStatus, now int64) []DirectAccessFailoverSuggestion {
	if status == nil {
		return []DirectAccessFailoverSuggestion{}
	}
	groupedInbound := make(map[string]struct{}, len(status.FailoverGroups))
	for _, group := range status.FailoverGroups {
		groupedInbound[group.InboundTag] = struct{}{}
	}

	egresses := make([]DirectAccessEgress, 0, len(status.WireGuardEgresses))
	for _, egress := range status.WireGuardEgresses {
		if strings.TrimSpace(egress.Tag) != "" {
			egresses = append(egresses, egress)
		}
	}
	suggestions := make([]DirectAccessFailoverSuggestion, 0, len(status.Locations))
	for _, location := range status.Locations {
		if !location.Enabled || location.Route.Kind != "fixed" || !location.Route.UsesWireGuard || strings.TrimSpace(location.InboundTag) == "" || strings.TrimSpace(location.Route.OutboundTag) == "" {
			continue
		}
		if _, exists := groupedInbound[location.InboundTag]; exists {
			continue
		}

		suggestion := DirectAccessFailoverSuggestion{
			InboundTag:         location.InboundTag,
			Location:           location.Label,
			PrimaryOutboundTag: location.Route.OutboundTag,
			Candidates:         []DirectAccessFailoverSuggestionCandidate{},
		}
		if location.Health != nil {
			healthCopy := *location.Health
			suggestion.PrimaryHealth = &healthCopy
		}
		country, proven := directAccessSuggestionCountry(location.Health, now)
		if !proven {
			suggestion.State = "needs-primary-evidence"
			suggestion.Reason = "the primary needs a fresh successful egress IP and country probe before PHOENIX can suggest same-location backups"
			suggestions = append(suggestions, suggestion)
			continue
		}

		suggestion.CountryCode = country
		allCandidates := make([]DirectAccessFailoverSuggestionCandidate, 0, len(egresses))
		for _, egress := range egresses {
			if egress.Tag == location.Route.OutboundTag {
				continue
			}
			candidateCountry, valid := directAccessSuggestionCountry(egress.Health, now)
			if !valid || candidateCountry != country || egress.Health == nil {
				continue
			}
			healthCopy := *egress.Health
			healthCopy.CountryCode = candidateCountry
			allCandidates = append(allCandidates, DirectAccessFailoverSuggestionCandidate{
				OutboundTag: egress.Tag,
				Health:      healthCopy,
			})
		}
		sort.Slice(allCandidates, func(i, j int) bool {
			leftDelay, rightDelay := directAccessSuggestionDelay(allCandidates[i].Health.Delay), directAccessSuggestionDelay(allCandidates[j].Health.Delay)
			if leftDelay == rightDelay {
				return allCandidates[i].OutboundTag < allCandidates[j].OutboundTag
			}
			return leftDelay < rightDelay
		})
		suggestion.EligibleBackupCount = len(allCandidates)
		if len(allCandidates) == 0 {
			suggestion.State = "no-same-country-backup"
			suggestion.Reason = "no other WireGuard egress currently has fresh successful egress-IP evidence for this observed country"
			suggestions = append(suggestions, suggestion)
			continue
		}
		if len(allCandidates) > directAccessFailoverMaxBackups {
			allCandidates = allCandidates[:directAccessFailoverMaxBackups]
		}
		suggestion.Candidates = allCandidates
		suggestion.State = "ready"
		suggestion.Reason = "the listed backups have fresh successful egress-IP evidence for the same observed country; staging still changes no route"
		suggestions = append(suggestions, suggestion)
	}
	return suggestions
}

func directAccessSuggestionCountry(health *DirectAccessHealth, now int64) (string, bool) {
	if health == nil || !health.Success || health.CheckedAt <= 0 || strings.TrimSpace(health.EgressIP) == "" {
		return "", false
	}
	if health.CheckedAt < now-int64(directAccessSuggestionEvidenceMaxAge/time.Millisecond) {
		return "", false
	}
	country := strings.ToUpper(strings.TrimSpace(health.CountryCode))
	if country == "" {
		return "", false
	}
	return country, true
}

func directAccessSuggestionDelay(delay int64) int64 {
	if delay <= 0 {
		return 1<<62 - 1
	}
	return delay
}
