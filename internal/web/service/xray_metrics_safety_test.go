package service

import "testing"

func TestXrayMetricsURLOnlyUsesLoopbackListener(t *testing.T) {
	for input, want := range map[string]string{
		"127.0.0.1:11111": "http://127.0.0.1:11111/debug/vars",
		"[::1]:11111":     "http://[::1]:11111/debug/vars",
		"localhost:11111": "http://127.0.0.1:11111/debug/vars",
	} {
		got, err := xrayMetricsURL(input)
		if err != nil || got != want {
			t.Errorf("xrayMetricsURL(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{
		":11111",
		"0.0.0.0:11111",
		"192.168.1.20:11111",
		"example.com:11111",
		"127.0.0.1:0",
		"127.0.0.1:not-a-port",
	} {
		if got, err := xrayMetricsURL(input); err == nil || got != "" {
			t.Errorf("xrayMetricsURL(%q) = %q, %v; unsafe listener was accepted", input, got, err)
		}
	}
}
