package service

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestListPagedNativeMatchesCompatibilityPath(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	now := time.Now().UnixMilli()

	inbound := model.Inbound{Tag: "native-page", Enable: true, Port: 41337, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	if err := db.Create(&inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	otherInbound := model.Inbound{Tag: "native-page-other", Enable: true, Port: 41338, Protocol: model.Trojan, Settings: `{"clients":[]}`}
	if err := db.Create(&otherInbound).Error; err != nil {
		t.Fatalf("create other inbound: %v", err)
	}

	clients := []model.ClientRecord{
		{Email: "alpha%_needle@example.test", Enable: true, TotalGB: 100, ExpiryTime: now + 7*24*60*60*1000, Group: "blue"},
		{Email: "beta@example.test", Enable: false, TotalGB: 0, Reset: 7, TgID: 99, Comment: "has note", Group: "red"},
		{Email: "gamma@example.test", Enable: true, TotalGB: 100, ExpiryTime: now - 60*60*1000, Group: "red"},
		{Email: "delta@example.test", Enable: true, TotalGB: 100, ExpiryTime: 0},
	}
	for i := range clients {
		if err := db.Create(&clients[i]).Error; err != nil {
			t.Fatalf("create client %q: %v", clients[i].Email, err)
		}
	}
	for _, link := range []model.ClientInbound{
		{ClientId: clients[0].Id, InboundId: inbound.Id},
		{ClientId: clients[1].Id, InboundId: inbound.Id},
		{ClientId: clients[1].Id, InboundId: otherInbound.Id},
		{ClientId: clients[2].Id, InboundId: otherInbound.Id},
	} {
		if err := db.Create(&link).Error; err != nil {
			t.Fatalf("create attachment: %v", err)
		}
	}
	for _, traffic := range []xray.ClientTraffic{
		{InboundId: inbound.Id, Email: clients[0].Email, Enable: true, Up: 20, Down: 30},
		{InboundId: inbound.Id, Email: clients[1].Email, Enable: false, Up: 1, Down: 2},
		{InboundId: otherInbound.Id, Email: clients[2].Email, Enable: true, Up: 70, Down: 40},
	} {
		if err := db.Create(&traffic).Error; err != nil {
			t.Fatalf("create traffic: %v", err)
		}
	}
	// The global overlay must remain visible in both the page row and summary.
	if err := db.Create(&model.ClientGlobalTraffic{MasterGuid: "native-page-master", Email: clients[0].Email, Up: 25, Down: 35}).Error; err != nil {
		t.Fatalf("create global traffic: %v", err)
	}

	svc := &ClientService{}
	inboundSvc := &InboundService{}
	params := []ClientPageParams{
		{Page: 1, PageSize: 2},
		{Page: 2, PageSize: 2},
		{Page: 1, PageSize: 25, Search: "%_needle"},
		{Page: 1, PageSize: 25, Inbound: stringInt(inbound.Id)},
		{Page: 1, PageSize: 25, Protocol: "vless"},
		{Page: 1, PageSize: 25, ExpiryFrom: now - 2*60*60*1000, ExpiryTo: now + 8*24*60*60*1000},
		{Page: 1, PageSize: 25, AutoRenew: "on"},
		{Page: 1, PageSize: 25, HasTgID: "yes"},
		{Page: 1, PageSize: 25, HasComment: "yes"},
		{Page: 1, PageSize: 25, Group: "red"},
		{Page: 1, PageSize: 25, Sort: "enable", Order: "descend"},
		{Page: 1, PageSize: 25, Sort: "email"},
		{Page: 1, PageSize: 25, Sort: "inboundIds", Order: "descend"},
		{Page: 1, PageSize: 25, Sort: "expiryTime"},
		{Page: 1, PageSize: 25, Sort: "createdAt", Order: "descend"},
		{Page: 1, PageSize: 25, Sort: "updatedAt", Order: "descend"},
	}
	for _, param := range params {
		param := param
		t.Run(clientPageParamsName(param), func(t *testing.T) {
			if !canUseNativeClientPaging(param) {
				t.Fatalf("params unexpectedly selected fallback: %#v", param)
			}
			got, err := svc.ListPaged(inboundSvc, nil, param)
			if err != nil {
				t.Fatalf("native list: %v", err)
			}
			want, err := svc.listPagedInMemory(inboundSvc, nil, param)
			if err != nil {
				t.Fatalf("compatibility list: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("native result differs from compatibility path\n got: %#v\nwant: %#v", got, want)
			}
		})
	}
}

func TestListGroupNamesMatchesGroupSummaries(t *testing.T) {
	setupConflictDB(t)
	db := database.GetDB()
	for _, client := range []model.ClientRecord{
		{Email: "group-blue@example.test", Enable: true, Group: "blue"},
		{Email: "group-red@example.test", Enable: true, Group: "red"},
		{Email: "ungrouped@example.test", Enable: true},
	} {
		if err := db.Create(&client).Error; err != nil {
			t.Fatalf("create client %q: %v", client.Email, err)
		}
	}
	for _, group := range []model.ClientGroup{
		{Name: "green"}, // preserved even before a client is assigned to it
		{Name: "red"},   // stored + assigned must still be returned once
	} {
		if err := db.Create(&group).Error; err != nil {
			t.Fatalf("create group %q: %v", group.Name, err)
		}
	}

	svc := &ClientService{}
	got, err := svc.ListGroupNames()
	if err != nil {
		t.Fatalf("list group names: %v", err)
	}
	summaries, err := svc.ListGroups()
	if err != nil {
		t.Fatalf("list group summaries: %v", err)
	}
	want := make([]string, 0, len(summaries))
	for _, summary := range summaries {
		want = append(want, summary.Name)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("group names = %#v, want summary names %#v", got, want)
	}
}

func TestNativeClientPageFilterDetection(t *testing.T) {
	setupConflictDB(t)
	inboundSvc := &InboundService{}
	cases := []struct {
		name   string
		params ClientPageParams
		want   bool
	}{
		{name: "default view", params: ClientPageParams{}, want: false},
		{name: "sort only", params: ClientPageParams{Sort: "createdAt", Order: "descend"}, want: false},
		{name: "blank values", params: ClientPageParams{Search: "  ", Group: " , ", AutoRenew: "later"}, want: false},
		{name: "search", params: ClientPageParams{Search: "needle"}, want: true},
		{name: "protocol", params: ClientPageParams{Protocol: "vless"}, want: true},
		{name: "inbound", params: ClientPageParams{Inbound: "12"}, want: true},
		{name: "expiry", params: ClientPageParams{ExpiryFrom: 1}, want: true},
		{name: "renewal", params: ClientPageParams{AutoRenew: "on"}, want: true},
		{name: "telegram", params: ClientPageParams{HasTgID: "yes"}, want: true},
		{name: "comment", params: ClientPageParams{HasComment: "no"}, want: true},
		{name: "group", params: ClientPageParams{Group: "blue"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got := nativeClientPageFilters(database.GetDB().Model(&model.ClientRecord{}), inboundSvc, tc.params)
			if got != tc.want {
				t.Fatalf("nativeClientPageFilters(%#v) filter flag = %t, want %t", tc.params, got, tc.want)
			}
		})
	}
}

func TestNativeClientPagingFallsBackForLiveOrScopedPredicates(t *testing.T) {
	scope := []string{"client@example.test"}
	cases := []ClientPageParams{
		{Filter: "online"},
		{UsageFrom: 1},
		{UsageTo: 1},
		{Sort: "traffic"},
		{Sort: "remaining"},
		{Sort: "lastOnline"},
		{ScopeEmails: &scope},
		{Reseller: "1"},
	}
	for _, params := range cases {
		if canUseNativeClientPaging(params) {
			t.Fatalf("params unexpectedly selected native paging: %#v", params)
		}
	}
}

func stringInt(value int) string {
	return strconv.Itoa(value)
}

func clientPageParamsName(params ClientPageParams) string {
	if params.Search != "" {
		return "search"
	}
	if params.Inbound != "" {
		return "inbound"
	}
	if params.Protocol != "" {
		return "protocol"
	}
	if params.ExpiryFrom != 0 || params.ExpiryTo != 0 {
		return "expiry"
	}
	if params.AutoRenew != "" {
		return "auto-renew"
	}
	if params.HasTgID != "" {
		return "telegram"
	}
	if params.HasComment != "" {
		return "comment"
	}
	if params.Group != "" {
		return "group"
	}
	if params.Sort != "" {
		return "sort-" + params.Sort + "-" + params.Order
	}
	return "page"
}
