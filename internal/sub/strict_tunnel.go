package sub

import (
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

type strictTunnelEndpointState struct {
	proxies []any
	strict  bool
}

func (s *SubService) strictTunnelExternalProxies(inbound *model.Inbound) ([]any, bool) {
	if inbound == nil {
		return nil, false
	}
	if s != nil && s.strictTunnelRoutes != nil {
		if cached, ok := s.strictTunnelRoutes[inbound.Id]; ok {
			return cached.proxies, cached.strict
		}
	}
	proxies, strict := strictTunnelExternalProxies(inbound)
	if s != nil && s.strictTunnelRoutes != nil {
		s.strictTunnelRoutes[inbound.Id] = strictTunnelEndpointState{proxies: proxies, strict: strict}
	}
	return proxies, strict
}

// strictTunnelExternalProxies returns whether this inbound is governed by at
// least one configured panel-managed strict Cloudflare route and, separately, the
// endpoints that are safe to publish right now.
//
// The distinction is security-critical: when a configured connector is
// starting, degraded, or has lost its local loopback origin, subscribers must
// get no profile for that inbound rather than silently falling back to its
// server IP. A database read error also fails closed for the same reason.
func strictTunnelExternalProxies(inbound *model.Inbound) ([]any, bool) {
	if inbound == nil || inbound.Id <= 0 {
		return nil, false
	}
	type row struct {
		Hostname         string
		Remark           string
		Status           string
		RouteEnabled     bool
		ConnectorEnabled bool
	}
	var rows []row
	err := database.GetDB().Table((model.CloudflareTunnelRoute{}).TableName()+" AS route").
		Select("route.hostname AS hostname, route.remark AS remark, route.enabled AS route_enabled, connector.enabled AS connector_enabled, connector.status AS status").
		// LEFT JOIN intentionally keeps an orphaned persisted route visible to
		// the decision. Treating it as absent would reopen normal direct output
		// after a partial/manual database deletion; its zero connector fields
		// instead cause a fail-closed empty endpoint set.
		Joins("LEFT JOIN "+(model.CloudflareTunnelConnector{}).TableName()+" AS connector ON connector.id = route.connector_id").
		Where("route.inbound_id = ?", inbound.Id).
		Order("route.hostname ASC, route.id ASC").Scan(&rows).Error
	if err != nil {
		return nil, true
	}
	if len(rows) == 0 {
		// Profiles created by the retired Edge metadata flow never proved that
		// the origin was behind a real tunnel. Suppress them (and the normal
		// direct address) until the operator creates a named-tunnel route.
		return nil, inboundHasRetiredManagedEdgeProfile(inbound)
	}
	if !listenIsInternalOnly(inbound.Listen) {
		return nil, true
	}
	proxies := make([]any, 0, len(rows))
	for _, route := range rows {
		if !route.RouteEnabled || !route.ConnectorEnabled || route.Status != "healthy" {
			continue
		}
		// Strict Tunnel profiles terminate client TLS at Cloudflare, so reuse
		// the emitter marker that clears origin certificate pins, ECH and other
		// origin-only client TLS hints.
		proxies = append(proxies, map[string]any{
			"forceTls":  "tls",
			"dest":      route.Hostname,
			"port":      float64(443),
			"sni":       route.Hostname,
			"host":      route.Hostname,
			"remark":    route.Remark,
			"managedBy": edgeAccessManagedByValue,
		})
	}
	return proxies, true
}

func inboundHasRetiredManagedEdgeProfile(inbound *model.Inbound) bool {
	stream := unmarshalStreamSettings(inbound.StreamSettings)
	external, _ := stream["externalProxy"].([]any)
	for _, raw := range external {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		managedBy, _ := entry[edgeAccessManagedByKey].(string)
		if managedBy == edgeAccessManagedByValue {
			return true
		}
	}
	return false
}
