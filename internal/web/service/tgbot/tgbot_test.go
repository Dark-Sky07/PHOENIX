package tgbot

import (
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoginAttemptDoesNotCarryPassword(t *testing.T) {
	typ := reflect.TypeFor[LoginAttempt]()
	if _, ok := typ.FieldByName("Password"); ok {
		t.Fatal("LoginAttempt must not carry attempted passwords")
	}
}

func TestIsSupportedBotProxyScheme(t *testing.T) {
	supported := []string{
		"socks5://127.0.0.1:1080",
		"http://127.0.0.1:8080",
		"https://127.0.0.1:8080",
	}
	for _, p := range supported {
		if !isSupportedBotProxyScheme(p) {
			t.Errorf("expected %q to be supported", p)
		}
	}
	unsupported := []string{"", "ftp://x", "127.0.0.1:1080", "socks4://1.2.3.4:1080"}
	for _, p := range unsupported {
		if isSupportedBotProxyScheme(p) {
			t.Errorf("expected %q to be unsupported", p)
		}
	}
}

func recordingDialTarget(t *testing.T, n int) (addr string, got chan []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	got = make(chan []byte, 1)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, n)
		m, _ := io.ReadFull(conn, buf)
		got <- buf[:m]
	}()
	return ln.Addr().String(), got
}

func TestTgbotProxyDialerSelectsHTTPForHTTPScheme(t *testing.T) {
	addr, got := recordingDialTarget(t, len("CONNECT "))
	tg := &Tgbot{}
	client := tg.createRobustFastHTTPClient("http://" + addr)
	if client.Dial == nil {
		t.Fatal("Dial must be set for an http:// proxy")
	}
	go func() { _, _ = client.Dial("example.com:443") }()
	select {
	case b := <-got:
		if string(b) != "CONNECT " {
			t.Fatalf("expected HTTP CONNECT to the proxy, got %q", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("proxy never received a connection")
	}
}

func TestTgbotProxyDialerSelectsSOCKSForSocks5Scheme(t *testing.T) {
	addr, got := recordingDialTarget(t, 1)
	tg := &Tgbot{}
	client := tg.createRobustFastHTTPClient("socks5://" + addr)
	if client.Dial == nil {
		t.Fatal("Dial must be set for a socks5:// proxy")
	}
	go func() { _, _ = client.Dial("example.com:443") }()
	select {
	case b := <-got:
		if len(b) != 1 || b[0] != 0x05 {
			t.Fatalf("expected SOCKS5 greeting (0x05), got %v", b)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("proxy never received a connection")
	}
}

func TestSubscriptionClientUsesDirectBoundedTransport(t *testing.T) {
	client := newSubscriptionHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("transport = %T, want *http.Transport", client.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("subscription client must not honor ambient proxy settings")
	}
	if transport.MaxResponseHeaderBytes != 64<<10 {
		t.Fatalf("MaxResponseHeaderBytes = %d, want %d", transport.MaxResponseHeaderBytes, 64<<10)
	}
}

func TestTgbotCustomAPIDialBlocksPrivateTargets(t *testing.T) {
	tg := &Tgbot{}
	// NewBot validates the URL before installing this guard; exercise the
	// final connection-boundary rule independently of a live Telegram API.
	client := tg.createRobustFastHTTPClient("")
	client.Dial = guardedPublicFastHTTPDial
	if _, err := client.Dial("127.0.0.1:443"); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("custom API dial to loopback must be blocked, got %v", err)
	}
}

func TestIsCommandForBotAllowsUntargetedCommand(t *testing.T) {
	if !isCommandForBot("/status", "panel_bot") {
		t.Fatal("untargeted commands must remain accepted")
	}
}

func TestIsCommandForBotAllowsMatchingUsername(t *testing.T) {
	if !isCommandForBot("/status@panel_bot", "Panel_Bot") {
		t.Fatal("commands targeted to this bot must be accepted")
	}
}

func TestIsCommandForBotRejectsOtherUsername(t *testing.T) {
	if isCommandForBot("/status@other_bot", "panel_bot") {
		t.Fatal("commands targeted to another bot must be ignored")
	}
}

func TestIsCommandForBotKeepsLegacyBehaviorWhenUsernameUnavailable(t *testing.T) {
	if !isCommandForBot("/status@panel_bot", "") {
		t.Fatal("commands must remain accepted when the current bot username is unavailable")
	}
}

func TestApproachingLimits(t *testing.T) {
	const (
		msPerDay = int64(86400000)
		giB      = int64(1073741824)
		now      = int64(1_700_000_000_000)
		day3     = 3 * msPerDay
		tenGiB   = 10 * giB
	)
	cases := []struct {
		name                        string
		expiryTime, total, up, down int64
		exDiff, trDiff              int64
		wantExpire, wantTraffic     bool
	}{
		{"no limits at all", 0, 0, 0, 0, day3, tenGiB, false, false},
		{"far from both limits", now + 30*msPerDay, 100 * giB, 1 * giB, 0, day3, tenGiB, false, false},
		{"inside expiry window", now + 2*msPerDay, 100 * giB, 1 * giB, 0, day3, tenGiB, true, false},
		{"inside traffic window", now + 30*msPerDay, 100 * giB, 95 * giB, 0, day3, tenGiB, false, true},
		{"inside both windows", now + msPerDay, 100 * giB, 92 * giB, 3 * giB, day3, tenGiB, true, true},
		{"zero threshold warns only after expiry passed", now - msPerDay, 0, 0, 0, 0, 0, true, false},
		{"zero threshold warns only after traffic exceeded", 0, 10 * giB, 11 * giB, 0, 0, 0, false, true},
		{"zero threshold silent while still in limits", now + msPerDay, 10 * giB, 1 * giB, 0, 0, 0, false, false},
		{"already-expired client inside window", now - msPerDay, 0, 0, 0, day3, 0, true, false},
		{"disabled expiry field is ignored", 0, 100 * giB, 1 * giB, 0, day3, tenGiB, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotExpire, gotTraffic := approachingLimits(now, tc.expiryTime, tc.total, tc.up, tc.down, tc.exDiff, tc.trDiff)
			if gotExpire != tc.wantExpire || gotTraffic != tc.wantTraffic {
				t.Fatalf("approachingLimits() = (%v, %v), want (%v, %v)",
					gotExpire, gotTraffic, tc.wantExpire, tc.wantTraffic)
			}
		})
	}
}

func TestClientDraftsAreScopedToTheirAdministrator(t *testing.T) {
	// A group chat has one chat ID but can contain several panel admins. Their
	// multi-step client forms must remain private to the administrator who
	// opened each form.
	const groupChatID, firstActorID, secondActorID = int64(-101), int64(1001), int64(2002)
	clearClientDraft(groupChatID, firstActorID)
	clearClientDraft(groupChatID, secondActorID)
	t.Cleanup(func() {
		clearClientDraft(groupChatID, firstActorID)
		clearClientDraft(groupChatID, secondActorID)
	})

	updateClientDraft(groupChatID, firstActorID, func(d *clientDraft) {
		d.email = "first-client"
		d.inboundID = 7
		d.inboundIDs = []int{7, 8}
	})
	updateClientDraft(groupChatID, secondActorID, func(d *clientDraft) {
		d.email = "second-client"
		d.inboundID = 9
		d.inboundIDs = []int{9}
	})
	updateClientDraft(groupChatID, firstActorID, func(d *clientDraft) { d.comment = "first comment" })

	first := getClientDraft(groupChatID, firstActorID)
	second := getClientDraft(groupChatID, secondActorID)
	if first.email != "first-client" || first.comment != "first comment" || !reflect.DeepEqual(first.inboundIDs, []int{7, 8}) {
		t.Fatalf("first chat draft = %#v", first)
	}
	if second.email != "second-client" || second.comment != "" || !reflect.DeepEqual(second.inboundIDs, []int{9}) {
		t.Fatalf("second chat draft was contaminated: %#v", second)
	}
}

func TestBroadcastDraftLifecycle(t *testing.T) {
	const chat = int64(42)

	if _, ok := takeBroadcastDraft(chat, chat); ok {
		t.Fatal("no draft must exist initially")
	}
	setBroadcastDraft(chat, chat, "hello all")
	text, ok := takeBroadcastDraft(chat, chat)
	if !ok || text != "hello all" {
		t.Fatalf("takeBroadcastDraft = (%q, %v)", text, ok)
	}
	if _, ok := takeBroadcastDraft(chat, chat); ok {
		t.Fatal("draft must be consumed exactly once")
	}
	setBroadcastDraft(chat, 1001, "first admin")
	setBroadcastDraft(chat, 2002, "second admin")
	if text, ok := takeBroadcastDraft(chat, 1001); !ok || text != "first admin" {
		t.Fatalf("first admin broadcast draft = (%q, %v)", text, ok)
	}
	if text, ok := takeBroadcastDraft(chat, 2002); !ok || text != "second admin" {
		t.Fatalf("second admin broadcast draft = (%q, %v)", text, ok)
	}

	if !tryStartBroadcast() {
		t.Fatal("first broadcast must start")
	}
	if tryStartBroadcast() {
		t.Fatal("overlapping broadcast must be refused")
	}
	finishBroadcast()
	if !tryStartBroadcast() {
		t.Fatal("broadcast must start again after finishing")
	}
	finishBroadcast()
}

// The broadcast preview must show exactly the literal text recipients will
// see: SendMsgToTgbot delivers with ParseMode=HTML, so any markup in the
// draft is escaped before preview and delivery.
func TestBroadcastPreviewEscapesHTML(t *testing.T) {
	tg := &Tgbot{}
	draft := `<b>bold</b> & "quotes"`
	got := tg.broadcastPreviewText(draft, 7)
	if strings.Contains(got, "<b>") {
		t.Fatalf("raw HTML must be escaped in preview, got %q", got)
	}
	if !strings.Contains(got, "&lt;b&gt;") || !strings.Contains(got, "&amp;") {
		t.Fatalf("escaped text missing from preview, got %q", got)
	}
}
