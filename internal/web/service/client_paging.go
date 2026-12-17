package service

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"gorm.io/gorm"
)

// ClientSlim is the row-shape used by the clients page. It drops fields the
// table never reads (UUID, password, auth, flow, security, reverse, tgId)
// so the list payload stays compact even when the panel manages thousands
// of clients. Modals that need the full record still call /get/:email.
type ClientSlim struct {
	Email            string              `json:"email"`
	SubID            string              `json:"subId"`
	Enable           bool                `json:"enable"`
	TotalGB          int64               `json:"totalGB"`
	ExpiryTime       int64               `json:"expiryTime"`
	LimitIP          int                 `json:"limitIp"`
	Reset            int                 `json:"reset"`
	Group            string              `json:"group,omitempty"`
	Comment          string              `json:"comment,omitempty"`
	InboundIds       []int               `json:"inboundIds"`
	Traffic          *xray.ClientTraffic `json:"traffic,omitempty"`
	SubLastUpdatedAt int64               `json:"subLastUpdatedAt,omitempty"`
	SubLastUserAgent string              `json:"subLastUserAgent,omitempty"`
	CreatedAt        int64               `json:"createdAt"`
	UpdatedAt        int64               `json:"updatedAt"`
}

// ClientPageParams are the query params accepted by /panel/api/clients/list/paged.
// All fields are optional — the empty value means "no filter" / defaults.
//
// Filter / Protocol / Inbound accept either a single value or a comma-separated
// list; matching is OR within a field and AND across fields. The numeric range
// fields treat 0 as "unset" on the lower bound and 0 (or negative) as
// "unbounded" on the upper bound.
type ClientPageParams struct {
	Page     int    `form:"page"`
	PageSize int    `form:"pageSize"`
	Search   string `form:"search"`
	Filter   string `form:"filter"`
	Protocol string `form:"protocol"`
	Inbound  string `form:"inbound"`
	Sort     string `form:"sort"`
	Order    string `form:"order"`

	ExpiryFrom int64  `form:"expiryFrom"`
	ExpiryTo   int64  `form:"expiryTo"`
	UsageFrom  int64  `form:"usageFrom"`
	UsageTo    int64  `form:"usageTo"`
	AutoRenew  string `form:"autoRenew"`
	HasTgID    string `form:"hasTgId"`
	HasComment string `form:"hasComment"`
	Group      string `form:"group"`
	// Reseller is an admin-only CSV of reseller IDs. A match is based on the
	// explicit ResellerClient ownership mapping, never merely on a shared
	// inbound association.
	Reseller string `form:"reseller"`

	// ScopeEmails, when non-nil, restricts the result to an explicit set of
	// client emails. It is set by the reseller-scoped controller path and is
	// deliberately not bindable from the query string.
	ScopeEmails *[]string `form:"-"`
	// ScopeInboundIDs redacts association IDs that are outside the reseller's
	// inbound scope. Client visibility and inbound visibility are separate, but
	// a reseller must not receive unrelated attachment metadata or an
	// unpartitionable email-level traffic/online aggregate.
	ScopeInboundIDs *map[int]struct{} `form:"-"`
}

// ClientPageResponse is the shape returned by ListPaged. `Total` is the
// row count in the DB; `Filtered` is the count after Search/Filter/Protocol
// were applied, before pagination. The page contains at most PageSize items.
// Summary is computed across the full DB row set so dashboard counters
// on the clients page stay stable as the user paginates/filters.
type ClientPageResponse struct {
	Items    []ClientSlim   `json:"items"`
	Total    int            `json:"total"`
	Filtered int            `json:"filtered"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
	Summary  ClientsSummary `json:"summary"`
	Groups   []string       `json:"groups"`
}

// ClientsSummary collects per-bucket counts plus the matching email lists so
// the clients page can render the dashboard stat cards and their hover
// popovers without shipping the full client array.
type ClientsSummary struct {
	Total    int      `json:"total"`
	Active   int      `json:"active"`
	Online   []string `json:"online"`
	Depleted []string `json:"depleted"`
	Expiring []string `json:"expiring"`
	Deactive []string `json:"deactive"`
}

const (
	clientPageDefaultSize = 25
	clientPageMaxSize     = 200
)

func scopedClientGroups(rows []ClientWithAttachments) []string {
	groupSet := make(map[string]struct{})
	for _, row := range rows {
		if group := strings.TrimSpace(row.Group); group != "" {
			groupSet[group] = struct{}{}
		}
	}
	groups := make([]string, 0, len(groupSet))
	for group := range groupSet {
		groups = append(groups, group)
	}
	slices.Sort(groups)
	return groups
}

// resellerClientEmailSet resolves the explicit ownership boundary used for
// the administrator's reseller filter. An inbound assignment is intentionally
// not enough: an inbound can be shared and must never make all of its clients
// appear to belong to a reseller.
func resellerClientEmailSet(resellerIDs []int) (map[string]struct{}, error) {
	allowed := make(map[string]struct{})
	if len(resellerIDs) == 0 {
		return allowed, nil
	}
	var emails []string
	if err := database.GetDB().Model(&model.ResellerClient{}).
		Where("reseller_id IN ?", resellerIDs).
		Pluck("email", &emails).Error; err != nil {
		return nil, err
	}
	for _, email := range emails {
		if key := transferEmailKey(email); key != "" {
			allowed[key] = struct{}{}
		}
	}
	return allowed, nil
}

// ListPaged uses database-side filtering, sorting and pagination for the
// ordinary administrator view. Live bucket filters, usage/global-traffic
// comparisons, and reseller scopes keep the established in-memory path: their
// exact visibility rules are security-sensitive and cannot be approximated by
// a generic SQL query.
func (s *ClientService) ListPaged(inboundSvc *InboundService, settingSvc *SettingService, params ClientPageParams) (*ClientPageResponse, error) {
	if canUseNativeClientPaging(params) {
		return s.listPagedNative(inboundSvc, settingSvc, params)
	}
	return s.listPagedInMemory(inboundSvc, settingSvc, params)
}

// canUseNativeClientPaging deliberately has a narrow contract. All supported
// predicates operate on durable client/association columns. The omitted cases
// need live online state or the exact global-traffic overlay, so retaining the
// tested fallback is safer for upgrades and reseller isolation.
func canUseNativeClientPaging(params ClientPageParams) bool {
	if params.ScopeEmails != nil || params.ScopeInboundIDs != nil || len(parseCSVInts(params.Reseller)) > 0 {
		return false
	}
	if len(parseCSVStrings(params.Filter)) > 0 || params.UsageFrom > 0 || params.UsageTo > 0 {
		return false
	}
	switch params.Sort {
	case "traffic", "remaining", "lastOnline":
		return false
	}
	return true
}

type clientPageSummaryRow struct {
	Email        string `gorm:"column:email"`
	Enable       bool   `gorm:"column:enable"`
	TotalGB      int64  `gorm:"column:total_gb"`
	ExpiryTime   int64  `gorm:"column:expiry_time"`
	TrafficID    int    `gorm:"column:traffic_id"`
	TrafficUp    int64  `gorm:"column:traffic_up"`
	TrafficDown  int64  `gorm:"column:traffic_down"`
	trafficIndex int
}

func (s *ClientService) listPagedNative(inboundSvc *InboundService, settingSvc *SettingService, params ClientPageParams) (*ClientPageResponse, error) {
	db := database.GetDB()
	page, pageSize := normalizedClientPage(params.Page, params.PageSize)

	var total int64
	if err := db.Model(&model.ClientRecord{}).Count(&total).Error; err != nil {
		return nil, err
	}

	filteredQuery, hasDurableFilter := nativeClientPageFilters(db.Model(&model.ClientRecord{}), inboundSvc, params)
	// The unfiltered view has exactly the same cardinality as `total`. Avoid a
	// second full-table COUNT on the common first page; filtered requests retain
	// their independent count for pagination and response compatibility.
	filtered := total
	if hasDurableFilter {
		if err := filteredQuery.Session(&gorm.Session{}).Count(&filtered).Error; err != nil {
			return nil, err
		}
	}

	offset := clientPageOffset(page, pageSize, filtered)
	var records []model.ClientRecord
	if err := filteredQuery.
		Select("clients.*").
		Order(nativeClientPageOrder(params.Sort, params.Order)).
		Offset(offset).
		Limit(pageSize).
		Find(&records).Error; err != nil {
		return nil, err
	}

	pageRows, err := clientRowsWithAttachmentsAndTraffic(db, records)
	if err != nil {
		return nil, err
	}
	items := make([]ClientSlim, 0, len(pageRows))
	for _, row := range pageRows {
		items = append(items, toClientSlim(row))
	}

	onlines := inboundSvc.GetOnlineClients()
	onlineSet := make(map[string]struct{}, len(onlines))
	for _, email := range onlines {
		if key := transferEmailKey(email); key != "" {
			onlineSet[key] = struct{}{}
		}
	}

	var expireDiffMs, trafficDiffBytes int64
	if settingSvc != nil {
		if v, err := settingSvc.GetExpireDiff(); err == nil {
			expireDiffMs = int64(v) * 86400000
		}
		if v, err := settingSvc.GetTrafficDiff(); err == nil {
			trafficDiffBytes = int64(v) * 1073741824
		}
	}

	summary, err := nativeClientsSummary(db, onlineSet, time.Now().UnixMilli(), expireDiffMs, trafficDiffBytes)
	if err != nil {
		return nil, err
	}
	groupNames, err := s.ListGroupNames()
	if err != nil {
		return nil, err
	}

	return &ClientPageResponse{
		Items:    items,
		Total:    int(total),
		Filtered: int(filtered),
		Page:     page,
		PageSize: pageSize,
		Summary:  summary,
		Groups:   groupNames,
	}, nil
}

func normalizedClientPage(page, pageSize int) (int, int) {
	if pageSize <= 0 {
		pageSize = clientPageDefaultSize
	}
	if pageSize > clientPageMaxSize {
		pageSize = clientPageMaxSize
	}
	if page <= 0 {
		page = 1
	}
	return page, pageSize
}

func clientPageOffset(page, pageSize int, filtered int64) int {
	if filtered <= 0 || page <= 1 {
		return 0
	}
	// Clamp out-of-range pages before multiplying. Besides matching the legacy
	// empty page behaviour, this avoids an integer overflow from untrusted
	// query parameters on 32-bit installations.
	maxOffset := filtered
	if int64(page-1) > maxOffset/int64(pageSize) {
		return int(maxOffset)
	}
	return (page - 1) * pageSize
}

func nativeClientPageFilters(query *gorm.DB, inboundSvc *InboundService, params ClientPageParams) (*gorm.DB, bool) {
	hasDurableFilter := false
	if needle := strings.ToLower(strings.TrimSpace(params.Search)); needle != "" {
		hasDurableFilter = true
		like := "%" + escapeClientPageLike(needle) + "%"
		query = query.Where(`(
			LOWER(clients.email) LIKE ? ESCAPE '\' OR
			LOWER(clients.sub_id) LIKE ? ESCAPE '\' OR
			LOWER(clients.comment) LIKE ? ESCAPE '\' OR
			LOWER(clients.uuid) LIKE ? ESCAPE '\' OR
			LOWER(clients.password) LIKE ? ESCAPE '\' OR
			LOWER(clients.auth) LIKE ? ESCAPE '\' OR
			LOWER(clients.sub_last_user_agent) LIKE ? ESCAPE '\'
		)`, like, like, like, like, like, like, like)
	}

	if protocols := parseCSVStrings(params.Protocol); len(protocols) > 0 {
		hasDurableFilter = true
		protocolInboundIDs := make([]int, 0)
		if inbounds, err := inboundSvc.GetAllInbounds(); err == nil {
			for _, inbound := range inbounds {
				if slices.Contains(protocols, strings.ToLower(string(inbound.Protocol))) {
					protocolInboundIDs = append(protocolInboundIDs, inbound.Id)
				}
			}
		}
		if len(protocolInboundIDs) == 0 {
			query = query.Where("1 = 0")
		} else {
			query = query.Where(`EXISTS (
				SELECT 1 FROM client_inbounds page_protocol_inbounds
				WHERE page_protocol_inbounds.client_id = clients.id
				AND page_protocol_inbounds.inbound_id IN ?
			)`, protocolInboundIDs)
		}
	}
	if inboundIDs := parseCSVInts(params.Inbound); len(inboundIDs) > 0 {
		hasDurableFilter = true
		query = query.Where(`EXISTS (
			SELECT 1 FROM client_inbounds page_inbounds
			WHERE page_inbounds.client_id = clients.id
			AND page_inbounds.inbound_id IN ?
		)`, inboundIDs)
	}
	if params.ExpiryFrom > 0 || params.ExpiryTo > 0 {
		hasDurableFilter = true
		query = query.Where("clients.expiry_time > 0")
		if params.ExpiryFrom > 0 {
			query = query.Where("clients.expiry_time >= ?", params.ExpiryFrom)
		}
		if params.ExpiryTo > 0 {
			query = query.Where("clients.expiry_time <= ?", params.ExpiryTo)
		}
	}
	switch strings.ToLower(strings.TrimSpace(params.AutoRenew)) {
	case "on":
		hasDurableFilter = true
		query = query.Where("clients.reset > 0")
	case "off":
		hasDurableFilter = true
		query = query.Where("clients.reset <= 0")
	}
	switch strings.ToLower(strings.TrimSpace(params.HasTgID)) {
	case "yes":
		hasDurableFilter = true
		query = query.Where("clients.tg_id <> 0")
	case "no":
		hasDurableFilter = true
		query = query.Where("clients.tg_id = 0")
	}
	switch strings.ToLower(strings.TrimSpace(params.HasComment)) {
	case "yes":
		hasDurableFilter = true
		query = query.Where("TRIM(clients.comment) <> ''")
	case "no":
		hasDurableFilter = true
		query = query.Where("TRIM(clients.comment) = ''")
	}
	if groups := parseCSVStrings(params.Group); len(groups) > 0 {
		hasDurableFilter = true
		query = query.Where("LOWER(TRIM(clients.group_name)) IN ?", groups)
	}
	return query, hasDurableFilter
}

func escapeClientPageLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `%`, `\%`)
	return strings.ReplaceAll(value, `_`, `\_`)
}

func nativeClientPageOrder(sortKey, order string) string {
	direction := "ASC"
	if order == "descend" {
		direction = "DESC"
	}
	switch sortKey {
	case "enable":
		return "clients.enable " + direction + ", clients.id ASC"
	case "email":
		return "LOWER(clients.email) " + direction + ", clients.id ASC"
	case "inboundIds":
		return "(SELECT COUNT(1) FROM client_inbounds page_order_inbounds WHERE page_order_inbounds.client_id = clients.id) " + direction + ", clients.id ASC"
	case "expiryTime":
		return "CASE WHEN clients.expiry_time > 0 THEN clients.expiry_time ELSE 4611686018427387903 END " + direction + ", clients.id ASC"
	case "createdAt":
		// sortClients uses the record ID as a secondary comparison for these
		// timestamps. Reversing the comparator also reverses that tie-breaker.
		return "clients.created_at " + direction + ", clients.id " + direction
	case "updatedAt":
		return "clients.updated_at " + direction + ", clients.id " + direction
	default:
		return "clients.id ASC"
	}
}

// nativeClientsSummary selects only the fields needed for the page's summary.
// It intentionally does not load client attachments or credential/config
// fields. The local traffic row is selected deterministically by normalized
// email, then the established global-overlay helper is reused so multi-node
// accounting preserves the legacy list path's global-traffic semantics.
func nativeClientsSummary(db *gorm.DB, onlineSet map[string]struct{}, nowMs, expireDiffMs, trafficDiffBytes int64) (ClientsSummary, error) {
	var rows []clientPageSummaryRow
	err := db.Table("clients").
		Select(`clients.email, clients.enable, clients.total_gb, clients.expiry_time,
			COALESCE(page_traffic.id, 0) AS traffic_id,
			COALESCE(page_traffic.up, 0) AS traffic_up,
			COALESCE(page_traffic.down, 0) AS traffic_down`).
		Joins(`LEFT JOIN (
			SELECT LOWER(TRIM(email)) AS email_key, MAX(id) AS id
			FROM client_traffics
			GROUP BY LOWER(TRIM(email))
		) AS page_traffic_keys ON page_traffic_keys.email_key = LOWER(TRIM(clients.email))`).
		Joins("LEFT JOIN client_traffics AS page_traffic ON page_traffic.id = page_traffic_keys.id").
		Order("clients.id ASC").
		Scan(&rows).Error
	if err != nil {
		return ClientsSummary{}, err
	}

	traffics := make([]xray.ClientTraffic, 0, len(rows))
	for i := range rows {
		rows[i].trafficIndex = -1
		if rows[i].TrafficID == 0 {
			continue
		}
		rows[i].trafficIndex = len(traffics)
		traffics = append(traffics, xray.ClientTraffic{
			Email: rows[i].Email,
			Up:    rows[i].TrafficUp,
			Down:  rows[i].TrafficDown,
		})
	}
	overlayGlobalTrafficValues(db, traffics)
	for i := range rows {
		if rows[i].trafficIndex < 0 {
			continue
		}
		traffic := traffics[rows[i].trafficIndex]
		rows[i].TrafficUp = traffic.Up
		rows[i].TrafficDown = traffic.Down
	}

	summary := ClientsSummary{
		Total:    len(rows),
		Online:   []string{},
		Depleted: []string{},
		Expiring: []string{},
		Deactive: []string{},
	}
	for _, row := range rows {
		used := int64(0)
		trafficKnown := row.TrafficID != 0
		if trafficKnown {
			used = row.TrafficUp + row.TrafficDown
		}
		exhausted := trafficKnown && row.TotalGB > 0 && used >= row.TotalGB
		expired := row.ExpiryTime > 0 && row.ExpiryTime <= nowMs
		if row.Enable {
			if _, ok := onlineSet[transferEmailKey(row.Email)]; ok {
				summary.Online = append(summary.Online, row.Email)
			}
		}
		if exhausted || expired {
			summary.Depleted = append(summary.Depleted, row.Email)
			continue
		}
		if !row.Enable {
			summary.Deactive = append(summary.Deactive, row.Email)
			continue
		}
		nearExpiry := row.ExpiryTime > 0 && row.ExpiryTime-nowMs < expireDiffMs
		nearLimit := trafficKnown && row.TotalGB > 0 && row.TotalGB-used < trafficDiffBytes
		if nearExpiry || nearLimit {
			summary.Expiring = append(summary.Expiring, row.Email)
		} else if row.TotalGB == 0 || trafficKnown {
			summary.Active++
		}
	}
	return summary, nil
}

// listPagedInMemory loads every client (with traffic + attachments) into memory. It remains the
// compatibility fallback for filters whose exact semantics depend on live state or
// a reseller-scoped view. It applies the requested filter / search / protocol
// predicates, sorts, and returns the requested page along with total and
// filtered counts.
func (s *ClientService) listPagedInMemory(inboundSvc *InboundService, settingSvc *SettingService, params ClientPageParams) (*ClientPageResponse, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	if params.ScopeEmails != nil {
		// Reseller session: everything below (totals, summary, groups) must be
		// computed from the scoped set only.
		allowed := make(map[string]struct{}, len(*params.ScopeEmails))
		for _, email := range *params.ScopeEmails {
			allowed[transferEmailKey(email)] = struct{}{}
		}
		scoped := make([]ClientWithAttachments, 0, len(allowed))
		for _, row := range all {
			if _, ok := allowed[transferEmailKey(row.Email)]; ok {
				scoped = append(scoped, row)
			}
		}
		all = scoped
	}
	// Only administrators may select another reseller. Reseller sessions are
	// already constrained by ScopeEmails; honoring this parameter there could
	// reveal ownership relationships through filtered counts.
	if params.ScopeEmails == nil {
		resellerIDs := parseCSVInts(params.Reseller)
		if len(resellerIDs) > 0 {
			allowed, err := resellerClientEmailSet(resellerIDs)
			if err != nil {
				return nil, err
			}
			owned := make([]ClientWithAttachments, 0, len(all))
			for _, row := range all {
				if _, ok := allowed[transferEmailKey(row.Email)]; ok {
					owned = append(owned, row)
				}
			}
			all = owned
		}
	}
	visibleScopedOnline := make(map[string]struct{}, len(all))
	if params.ScopeEmails != nil {
		// The explicit ResellerClient mapping authorizes aggregate online and
		// traffic state. It is not safe to infer visibility from inbound
		// ownership because a mapped client may also be attached to an admin
		// inbound; the aggregate's inboundId is redacted below.
		for i := range all {
			visibleScopedOnline[transferEmailKey(all[i].Email)] = struct{}{}
		}
	}
	if params.ScopeInboundIDs != nil {
		for i := range all {
			originalIDs := append([]int(nil), all[i].InboundIds...)
			ids := all[i].InboundIds[:0]
			for _, id := range originalIDs {
				if _, ok := (*params.ScopeInboundIDs)[id]; ok {
					ids = append(ids, id)
				}
			}
			all[i].InboundIds = ids
			if all[i].Traffic != nil {
				traffic := *all[i].Traffic
				traffic.InboundId = 0
				all[i].Traffic = &traffic
			}
		}
	}
	total := len(all)

	pageSize := params.PageSize
	if pageSize <= 0 {
		pageSize = clientPageDefaultSize
	}
	if pageSize > clientPageMaxSize {
		pageSize = clientPageMaxSize
	}
	page := params.Page
	if page <= 0 {
		page = 1
	}

	protocols := parseCSVStrings(params.Protocol)
	inboundIDs := parseCSVInts(params.Inbound)
	buckets := parseCSVStrings(params.Filter)

	var protocolByInbound map[int]string
	if len(protocols) > 0 {
		inbounds, err := inboundSvc.GetAllInbounds()
		if err == nil {
			protocolByInbound = make(map[int]string, len(inbounds))
			for _, ib := range inbounds {
				protocolByInbound[ib.Id] = string(ib.Protocol)
			}
		}
	}

	onlines := inboundSvc.GetOnlineClients()
	onlineSet := make(map[string]struct{}, len(onlines))
	visibleOnline := map[string]struct{}(nil)
	if params.ScopeInboundIDs != nil {
		// Online state is email-keyed and cannot be split by inbound. Only
		// expose it for clients whose complete association set is in scope.
		visibleOnline = visibleScopedOnline
	}
	for _, e := range onlines {
		if key := transferEmailKey(e); key != "" {
			if visibleOnline != nil {
				if _, ok := visibleOnline[key]; !ok {
					continue
				}
			}
			onlineSet[key] = struct{}{}
		}
	}

	var expireDiffMs, trafficDiffBytes int64
	if settingSvc != nil {
		if v, err := settingSvc.GetExpireDiff(); err == nil {
			expireDiffMs = int64(v) * 86400000
		}
		if v, err := settingSvc.GetTrafficDiff(); err == nil {
			trafficDiffBytes = int64(v) * 1073741824
		}
	}

	nowMs := time.Now().UnixMilli()
	summary := buildClientsSummary(all, onlineSet, nowMs, expireDiffMs, trafficDiffBytes)

	needle := strings.ToLower(strings.TrimSpace(params.Search))

	filtered := make([]ClientWithAttachments, 0, len(all))
	for _, c := range all {
		if needle != "" && !clientMatchesSearch(c, needle) {
			continue
		}
		if len(protocols) > 0 && !clientMatchesAnyProtocol(c, protocols, protocolByInbound) {
			continue
		}
		if len(inboundIDs) > 0 && !clientMatchesAnyInbound(c, inboundIDs) {
			continue
		}
		if len(buckets) > 0 && !clientMatchesAnyBucket(c, buckets, onlineSet, nowMs, expireDiffMs, trafficDiffBytes) {
			continue
		}
		if !clientMatchesExpiryRange(c, params.ExpiryFrom, params.ExpiryTo) {
			continue
		}
		if !clientMatchesUsageRange(c, params.UsageFrom, params.UsageTo) {
			continue
		}
		if !clientMatchesAutoRenew(c, params.AutoRenew) {
			continue
		}
		if !clientMatchesHasTgID(c, params.HasTgID) {
			continue
		}
		if !clientMatchesHasComment(c, params.HasComment) {
			continue
		}
		if !clientMatchesAnyGroup(c, params.Group) {
			continue
		}
		filtered = append(filtered, c)
	}

	sortClients(filtered, params.Sort, params.Order)

	filteredCount := len(filtered)
	start := (page - 1) * pageSize
	end := start + pageSize
	if start > filteredCount {
		start = filteredCount
	}
	if end > filteredCount {
		end = filteredCount
	}
	pageRows := filtered[start:end]

	items := make([]ClientSlim, 0, len(pageRows))
	for _, c := range pageRows {
		items = append(items, toClientSlim(c))
	}

	var groups []string
	if params.ScopeEmails != nil {
		// Client groups are global database rows, but the paged response is a
		// reseller-facing representation too. Derive this picker from the
		// already scoped client rows so group names belonging only to another
		// tenant cannot leak through an otherwise correctly filtered list.
		groups = scopedClientGroups(all)
	} else {
		var gErr error
		groups, gErr = s.ListGroupNames()
		if gErr != nil {
			return nil, gErr
		}
	}

	return &ClientPageResponse{
		Items:    items,
		Total:    total,
		Filtered: filteredCount,
		Page:     page,
		PageSize: pageSize,
		Summary:  summary,
		Groups:   groups,
	}, nil
}

func buildClientsSummary(all []ClientWithAttachments, onlineSet map[string]struct{}, nowMs, expireDiffMs, trafficDiffBytes int64) ClientsSummary {
	s := ClientsSummary{
		Total:    len(all),
		Online:   []string{},
		Depleted: []string{},
		Expiring: []string{},
		Deactive: []string{},
	}
	for _, c := range all {
		used := int64(0)
		trafficKnown := c.Traffic != nil
		if trafficKnown {
			used = c.Traffic.Up + c.Traffic.Down
		}
		exhausted := trafficKnown && c.TotalGB > 0 && used >= c.TotalGB
		expired := c.ExpiryTime > 0 && c.ExpiryTime <= nowMs
		if c.Enable {
			if _, ok := onlineSet[transferEmailKey(c.Email)]; ok {
				s.Online = append(s.Online, c.Email)
			}
		}
		if exhausted || expired {
			s.Depleted = append(s.Depleted, c.Email)
			continue
		}
		if !c.Enable {
			s.Deactive = append(s.Deactive, c.Email)
			continue
		}
		nearExpiry := c.ExpiryTime > 0 && c.ExpiryTime-nowMs < expireDiffMs
		nearLimit := trafficKnown && c.TotalGB > 0 && c.TotalGB-used < trafficDiffBytes
		if nearExpiry || nearLimit {
			s.Expiring = append(s.Expiring, c.Email)
		} else if c.TotalGB == 0 || trafficKnown {
			// A finite quota with redacted traffic is unknown, not active:
			// do not turn a shared client's hidden usage into a false
			// dashboard classification. Unlimited clients do not need a
			// traffic row to be classified as active.
			s.Active++
		}
	}
	return s
}

func toClientSlim(c ClientWithAttachments) ClientSlim {
	return ClientSlim{
		Email:            c.Email,
		SubID:            c.SubID,
		Enable:           c.Enable,
		TotalGB:          c.TotalGB,
		ExpiryTime:       c.ExpiryTime,
		LimitIP:          c.LimitIP,
		Reset:            c.Reset,
		Group:            c.Group,
		Comment:          c.Comment,
		InboundIds:       c.InboundIds,
		Traffic:          c.Traffic,
		SubLastUpdatedAt: c.SubLastUpdatedAt,
		SubLastUserAgent: c.SubLastUserAgent,
		CreatedAt:        c.CreatedAt,
		UpdatedAt:        c.UpdatedAt,
	}
}

func clientMatchesSearch(c ClientWithAttachments, needle string) bool {
	if needle == "" {
		return true
	}
	candidates := [...]string{c.Email, c.SubID, c.Comment, c.UUID, c.Password, c.Auth, c.SubLastUserAgent}
	for _, v := range candidates {
		if v != "" && strings.Contains(strings.ToLower(v), needle) {
			return true
		}
	}
	return false
}

// parseCSVStrings splits a comma-separated list, trims/lower-cases each item,
// and drops blanks. Returns nil when the input has no usable entries — the
// caller can then skip the predicate entirely.
func parseCSVStrings(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.ToLower(strings.TrimSpace(p))
		if s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseCSVInts is parseCSVStrings for positive integer IDs; non-numeric or
// non-positive entries are silently dropped.
func parseCSVInts(raw string) []int {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" {
			continue
		}
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func clientMatchesAnyProtocol(c ClientWithAttachments, protocols []string, byInbound map[int]string) bool {
	for _, id := range c.InboundIds {
		p := byInbound[id]
		if p == "" {
			continue
		}
		if slices.Contains(protocols, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func clientMatchesAnyInbound(c ClientWithAttachments, inboundIds []int) bool {
	for _, id := range c.InboundIds {
		if slices.Contains(inboundIds, id) {
			return true
		}
	}
	return false
}

func clientMatchesAnyBucket(c ClientWithAttachments, buckets []string, onlineSet map[string]struct{}, nowMs, expireDiffMs, trafficDiffBytes int64) bool {
	for _, b := range buckets {
		if clientMatchesBucket(c, b, onlineSet, nowMs, expireDiffMs, trafficDiffBytes) {
			return true
		}
	}
	return false
}

func clientMatchesExpiryRange(c ClientWithAttachments, fromMs, toMs int64) bool {
	if fromMs <= 0 && toMs <= 0 {
		return true
	}
	// expiryTime of 0 means "never expires"; treat it as outside any bounded
	// range so users filtering by date see only clients with concrete expiries.
	if c.ExpiryTime == 0 {
		return false
	}
	// Negative expiry is the "delayed start" sentinel; same treatment as never.
	if c.ExpiryTime < 0 {
		return false
	}
	if fromMs > 0 && c.ExpiryTime < fromMs {
		return false
	}
	if toMs > 0 && c.ExpiryTime > toMs {
		return false
	}
	return true
}

func clientMatchesUsageRange(c ClientWithAttachments, fromBytes, toBytes int64) bool {
	if fromBytes <= 0 && toBytes <= 0 {
		return true
	}
	if c.Traffic == nil {
		// Unknown/redacted traffic is not evidence for either side of a
		// usage range. In particular, never let a shared client's hidden
		// usage match an upper-bound filter as if it were zero.
		return false
	}
	used := c.Traffic.Up + c.Traffic.Down
	if fromBytes > 0 && used < fromBytes {
		return false
	}
	if toBytes > 0 && used > toBytes {
		return false
	}
	return true
}

func clientMatchesAutoRenew(c ClientWithAttachments, mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on":
		return c.Reset > 0
	case "off":
		return c.Reset <= 0
	}
	return true
}

func clientMatchesHasTgID(c ClientWithAttachments, mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "yes":
		return c.TgID != 0
	case "no":
		return c.TgID == 0
	}
	return true
}

func clientMatchesHasComment(c ClientWithAttachments, mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "yes":
		return strings.TrimSpace(c.Comment) != ""
	case "no":
		return strings.TrimSpace(c.Comment) == ""
	}
	return true
}

func clientMatchesAnyGroup(c ClientWithAttachments, csv string) bool {
	groups := parseCSVStrings(csv)
	if len(groups) == 0 {
		return true
	}
	current := strings.TrimSpace(c.Group)
	for _, g := range groups {
		if g == "" {
			if current == "" {
				return true
			}
			continue
		}
		if strings.EqualFold(g, current) {
			return true
		}
	}
	return false
}

func clientMatchesBucket(c ClientWithAttachments, bucket string, onlineSet map[string]struct{}, nowMs, expireDiffMs, trafficDiffBytes int64) bool {
	if bucket == "" {
		return true
	}
	used := int64(0)
	trafficKnown := c.Traffic != nil
	if trafficKnown {
		used = c.Traffic.Up + c.Traffic.Down
	}
	exhausted := trafficKnown && c.TotalGB > 0 && used >= c.TotalGB
	expired := c.ExpiryTime > 0 && c.ExpiryTime <= nowMs
	switch bucket {
	case "online":
		if onlineSet == nil {
			return false
		}
		_, ok := onlineSet[transferEmailKey(c.Email)]
		return ok && c.Enable
	case "depleted":
		return exhausted || expired
	case "deactive":
		return !c.Enable
	case "active":
		return c.Enable && !expired && (c.TotalGB == 0 || trafficKnown) && !exhausted
	case "expiring":
		if !c.Enable || exhausted || expired {
			return false
		}
		nearExpiry := c.ExpiryTime > 0 && c.ExpiryTime-nowMs < expireDiffMs
		nearLimit := trafficKnown && c.TotalGB > 0 && c.TotalGB-used < trafficDiffBytes
		return nearExpiry || nearLimit
	}
	return true
}

func sortClients(rows []ClientWithAttachments, sortKey, order string) {
	if sortKey == "" {
		return
	}
	desc := order == "descend"
	less := func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch sortKey {
		case "enable":
			if a.Enable == b.Enable {
				return false
			}
			return !a.Enable && b.Enable
		case "email":
			return strings.ToLower(a.Email) < strings.ToLower(b.Email)
		case "inboundIds":
			return len(a.InboundIds) < len(b.InboundIds)
		case "traffic":
			ua := int64(0)
			if a.Traffic != nil {
				ua = a.Traffic.Up + a.Traffic.Down
			}
			ub := int64(0)
			if b.Traffic != nil {
				ub = b.Traffic.Up + b.Traffic.Down
			}
			return ua < ub
		case "remaining":
			ra := int64(1<<62 - 1)
			if a.TotalGB > 0 {
				used := int64(0)
				if a.Traffic != nil {
					used = a.Traffic.Up + a.Traffic.Down
				}
				ra = a.TotalGB - used
			}
			rb := int64(1<<62 - 1)
			if b.TotalGB > 0 {
				used := int64(0)
				if b.Traffic != nil {
					used = b.Traffic.Up + b.Traffic.Down
				}
				rb = b.TotalGB - used
			}
			return ra < rb
		case "expiryTime":
			ea := int64(1<<62 - 1)
			if a.ExpiryTime > 0 {
				ea = a.ExpiryTime
			}
			eb := int64(1<<62 - 1)
			if b.ExpiryTime > 0 {
				eb = b.ExpiryTime
			}
			return ea < eb
		case "createdAt":
			if a.CreatedAt == b.CreatedAt {
				return a.Id < b.Id
			}
			return a.CreatedAt < b.CreatedAt
		case "updatedAt":
			if a.UpdatedAt == b.UpdatedAt {
				return a.Id < b.Id
			}
			return a.UpdatedAt < b.UpdatedAt
		case "lastOnline":
			la := int64(0)
			if a.Traffic != nil {
				la = a.Traffic.LastOnline
			}
			lb := int64(0)
			if b.Traffic != nil {
				lb = b.Traffic.LastOnline
			}
			if la == lb {
				return a.Id < b.Id
			}
			return la < lb
		}
		return false
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if desc {
			return less(j, i)
		}
		return less(i, j)
	})
}
