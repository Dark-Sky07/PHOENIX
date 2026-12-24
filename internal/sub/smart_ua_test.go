package sub

import (
	"testing"
)

func TestDetectClientProfile(t *testing.T) {
	tests := []struct {
		name              string
		ua                string
		wantFamily        string
		wantFormat        string
		wantFragment      bool
		wantNoise         bool
		wantFinalMask     bool
	}{
		{name: "v2rayNG", ua: "v2rayNG/1.9.10", wantFamily: "v2rayng", wantFormat: "json", wantFragment: true, wantNoise: true, wantFinalMask: true},
		{name: "v2rayN", ua: "v2rayN/7.0.0", wantFamily: "v2rayn", wantFormat: "json", wantFragment: true, wantNoise: true, wantFinalMask: true},
		{name: "Happ", ua: "Happ/2.1.0", wantFamily: "happ", wantFormat: "json", wantFragment: true, wantNoise: true, wantFinalMask: true},
		{name: "Streisand", ua: "Streisand/1.4", wantFamily: "streisand", wantFormat: "links", wantFragment: true, wantNoise: true, wantFinalMask: false},
		{name: "Shadowrocket", ua: "Shadowrocket/2025", wantFamily: "shadowrocket", wantFormat: "links", wantFragment: true, wantNoise: false, wantFinalMask: false},
		{name: "Clash", ua: "clash-verge/2.0", wantFamily: "clash", wantFormat: "clash", wantFragment: false, wantNoise: false, wantFinalMask: false},
		{name: "Mihomo", ua: "mihomo/1.19", wantFamily: "clash", wantFormat: "clash", wantFragment: false, wantNoise: false, wantFinalMask: false},
		{name: "sing-box", ua: "sing-box 1.10.0", wantFamily: "sing-box", wantFormat: "singbox", wantFragment: false, wantNoise: false, wantFinalMask: false},
		{name: "Hiddify", ua: "HiddifyNext/2.5", wantFamily: "hiddify", wantFormat: "singbox", wantFragment: true, wantNoise: false, wantFinalMask: false},
		{name: "Karing", ua: "Karing/1.0", wantFamily: "karing", wantFormat: "singbox", wantFragment: true, wantNoise: false, wantFinalMask: false},
		{name: "NekoBox", ua: "NekoBox/1.3", wantFamily: "nekobox", wantFormat: "singbox", wantFragment: false, wantNoise: false, wantFinalMask: false},
		{name: "empty", ua: "   ", wantFamily: "unknown", wantFormat: "links", wantFragment: false, wantNoise: false, wantFinalMask: false},
		{name: "unknown", ua: "curl/8.5.0", wantFamily: "unknown", wantFormat: "links", wantFragment: false, wantNoise: false, wantFinalMask: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectClientProfile(tc.ua)
			if got.Family != tc.wantFamily || got.Format != tc.wantFormat ||
				got.SupportsFragment != tc.wantFragment || got.SupportsNoise != tc.wantNoise ||
				got.SupportsFinalMask != tc.wantFinalMask {
				t.Fatalf("DetectClientProfile(%q) = %+v, want family=%s format=%s frag=%v noise=%v fm=%v",
					tc.ua, got, tc.wantFamily, tc.wantFormat, tc.wantFragment, tc.wantNoise, tc.wantFinalMask)
			}
		})
	}
}

func TestShouldApplyFragmentNoise(t *testing.T) {
	capable := DetectClientProfile("v2rayNG/1.9.10")
	clash := DetectClientProfile("clash-verge/2.0")
	unknown := DetectClientProfile("curl/8.5.0")

	defaultOpts := DefaultFragmentNoiseOptions()
	enabledOpts := defaultOpts
	enabledOpts.Enabled = true

	if ShouldApplyFragmentNoise(defaultOpts, capable, "") {
		t.Fatal("expected default disabled options to return false")
	}
	if !ShouldApplyFragmentNoise(enabledOpts, capable, "") {
		t.Fatal("expected enabled options to return true for capable client")
	}
	if ShouldApplyFragmentNoise(enabledOpts, clash, "") {
		t.Fatal("expected Clash client to return false even when enabled")
	}
	if ShouldApplyFragmentNoise(enabledOpts, unknown, "") {
		t.Fatal("expected unknown client to return false even when enabled")
	}
	if !ShouldApplyFragmentNoise(defaultOpts, capable, "1") {
		t.Fatal("expected queryOverride=1 to enable for capable client")
	}
	if !ShouldApplyFragmentNoise(defaultOpts, capable, "true") {
		t.Fatal("expected queryOverride=true to enable for capable client")
	}
	if ShouldApplyFragmentNoise(enabledOpts, capable, "0") {
		t.Fatal("expected queryOverride=0 to disable")
	}
	if ShouldApplyFragmentNoise(enabledOpts, capable, "false") {
		t.Fatal("expected queryOverride=false to disable")
	}
}

func TestBuildFragmentNoiseFinalMask(t *testing.T) {
	defaults := DefaultFragmentNoiseOptions()

	capable := DetectClientProfile("v2rayNG/1.9.10")
	mask := BuildFragmentNoiseFinalMask(FragmentNoiseOptions{}, capable)
	if mask == nil {
		t.Fatal("expected non-nil finalmask for capable client")
	}
	tcp, ok := mask["tcp"].([]any)
	if !ok || len(tcp) != 1 {
		t.Fatalf("expected 1 tcp fragment entry, got %#v", mask["tcp"])
	}
	tcpEntry, ok := tcp[0].(map[string]any)
	if !ok || tcpEntry["type"] != "fragment" {
		t.Fatalf("expected tcp fragment type, got %#v", tcp[0])
	}
	tcpSettings, ok := tcpEntry["settings"].(map[string]any)
	if !ok || tcpSettings["packets"] != defaults.FragmentPackets || tcpSettings["length"] != defaults.FragmentLength || tcpSettings["delay"] != defaults.FragmentInterval {
		t.Fatalf("unexpected tcp settings: %#v", tcpEntry["settings"])
	}

	udp, ok := mask["udp"].([]any)
	if !ok || len(udp) != 1 {
		t.Fatalf("expected 1 udp noise entry, got %#v", mask["udp"])
	}
	udpEntry, ok := udp[0].(map[string]any)
	if !ok || udpEntry["type"] != "noise" {
		t.Fatalf("expected udp noise type, got %#v", udp[0])
	}

	shadowrocket := DetectClientProfile("Shadowrocket/2025")
	srMask := BuildFragmentNoiseFinalMask(FragmentNoiseOptions{}, shadowrocket)
	if srMask == nil {
		t.Fatal("expected non-nil finalmask for Shadowrocket")
	}
	if _, hasTCP := srMask["tcp"]; !hasTCP {
		t.Fatal("expected Shadowrocket finalmask to include tcp fragment")
	}
	if _, hasUDP := srMask["udp"]; hasUDP {
		t.Fatal("expected Shadowrocket finalmask to omit udp noise")
	}

	clash := DetectClientProfile("clash-verge/2.0")
	if got := BuildFragmentNoiseFinalMask(FragmentNoiseOptions{}, clash); got != nil {
		t.Fatalf("expected nil finalmask for Clash, got %#v", got)
	}
}
