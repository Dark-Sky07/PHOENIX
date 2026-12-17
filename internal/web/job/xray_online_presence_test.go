package job

import (
	"slices"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/xray"
)

func TestOnlinePresenceMergesIdleLiveConnectionsWithTrafficDeltas(t *testing.T) {
	active, delta := onlineEmailsFromDeltas([]*xray.ClientTraffic{
		{Email: "transferred@example.test", Up: 12},
		{Email: "idle@example.test"},
		{Email: "", Up: 1}, // malformed runtime entry must not create a blank online client
		nil,
		{Email: "downloaded@example.test", Down: 42},
	})
	active, liveOnly := mergeLiveOnlineEmails(active, delta, []xray.OnlineUser{
		{Email: "transferred@example.test"}, // already present through a delta
		{Email: "idle@example.test"},        // live despite no traffic this poll
		{Email: "idle@example.test"},        // malformed duplicate must not double count
		{Email: ""},
	})

	slices.Sort(active)
	slices.Sort(liveOnly)
	if want := []string{"downloaded@example.test", "idle@example.test", "transferred@example.test"}; !slices.Equal(active, want) {
		t.Fatalf("active emails = %v, want %v", active, want)
	}
	if want := []string{"idle@example.test"}; !slices.Equal(liveOnly, want) {
		t.Fatalf("live-only emails = %v, want %v", liveOnly, want)
	}
}

func TestOnlinePresenceLegacyFallbackUsesOnlyTrafficDeltas(t *testing.T) {
	active, _ := onlineEmailsFromDeltas([]*xray.ClientTraffic{
		{Email: "legacy@example.test", Up: 1},
		{Email: "idle@example.test"},
	})
	if want := []string{"legacy@example.test"}; !slices.Equal(active, want) {
		t.Fatalf("legacy active emails = %v, want %v", active, want)
	}
}
