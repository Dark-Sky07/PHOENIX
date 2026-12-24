package sub

import (
	"strings"
)

// ClientProfile describes capabilities inferred from a subscription request User-Agent.
type ClientProfile struct {
	Family            string `json:"family"`
	Format            string `json:"format"`
	SupportsFragment  bool   `json:"supportsFragment"`
	SupportsNoise     bool   `json:"supportsNoise"`
	SupportsFinalMask bool   `json:"supportsFinalMask"`
}

// FragmentNoiseOptions controls optional global fragment/noise injection for
// compatible subscription clients. Disabled by default (Enabled=false) so
// existing subscription URLs keep returning identical output unless opted in.
type FragmentNoiseOptions struct {
	Enabled          bool
	FragmentPackets  string
	FragmentLength   string
	FragmentInterval string
	NoiseType        string
	NoisePacket      string
	NoiseDelay       string
	NoiseApplyTo     string
}

// DefaultFragmentNoiseOptions returns conservative fragment/noise defaults.
func DefaultFragmentNoiseOptions() FragmentNoiseOptions {
	return FragmentNoiseOptions{
		Enabled:          false,
		FragmentPackets:  "tlshello",
		FragmentLength:   "100-200",
		FragmentInterval: "10-20",
		NoiseType:        "rand",
		NoisePacket:      "10-20",
		NoiseDelay:       "10-16",
		NoiseApplyTo:     "ip",
	}
}

// DetectClientProfile classifies common proxy clients from their HTTP User-Agent.
func DetectClientProfile(userAgent string) ClientProfile {
	ua := strings.ToLower(strings.TrimSpace(userAgent))
	switch {
	case ua == "":
		return ClientProfile{Family: "unknown", Format: "links"}
	case strings.Contains(ua, "v2rayng"):
		return ClientProfile{Family: "v2rayng", Format: "json", SupportsFragment: true, SupportsNoise: true, SupportsFinalMask: true}
	case strings.Contains(ua, "v2rayn"):
		return ClientProfile{Family: "v2rayn", Format: "json", SupportsFragment: true, SupportsNoise: true, SupportsFinalMask: true}
	case strings.Contains(ua, "happ"):
		return ClientProfile{Family: "happ", Format: "json", SupportsFragment: true, SupportsNoise: true, SupportsFinalMask: true}
	case strings.Contains(ua, "streisand"):
		return ClientProfile{Family: "streisand", Format: "links", SupportsFragment: true, SupportsNoise: true}
	case strings.Contains(ua, "shadowrocket"):
		return ClientProfile{Family: "shadowrocket", Format: "links", SupportsFragment: true}
	case strings.Contains(ua, "mihomo"), strings.Contains(ua, "clash"):
		return ClientProfile{Family: "clash", Format: "clash"}
	case strings.Contains(ua, "hiddify"):
		return ClientProfile{Family: "hiddify", Format: "singbox", SupportsFragment: true}
	case strings.Contains(ua, "sing-box"), strings.Contains(ua, "singbox"), strings.Contains(ua, "sfa"), strings.Contains(ua, "sfi"):
		return ClientProfile{Family: "sing-box", Format: "singbox"}
	case strings.Contains(ua, "karing"):
		return ClientProfile{Family: "karing", Format: "singbox", SupportsFragment: true}
	case strings.Contains(ua, "nekobox"), strings.Contains(ua, "nekoray"):
		return ClientProfile{Family: "nekobox", Format: "singbox"}
	default:
		return ClientProfile{Family: "unknown", Format: "links"}
	}
}

// ShouldApplyFragmentNoise determines whether global fragment/noise settings
// should be injected for a request. Opt-in by default; supports queryOverride
// values "1"/"true" (enable) and "0"/"false" (disable).
func ShouldApplyFragmentNoise(opts FragmentNoiseOptions, profile ClientProfile, queryOverride string) bool {
	if !profile.SupportsFragment && !profile.SupportsNoise {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(queryOverride)) {
	case "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	default:
		return opts.Enabled
	}
}

// BuildFragmentNoiseFinalMask constructs a finalmask overlay compatible with
// mergeFinalMask in json_service.go. Returns nil when the profile supports
// neither fragment nor noise.
func BuildFragmentNoiseFinalMask(opts FragmentNoiseOptions, profile ClientProfile) map[string]any {
	defaults := DefaultFragmentNoiseOptions()
	if opts.FragmentPackets == "" {
		opts.FragmentPackets = defaults.FragmentPackets
	}
	if opts.FragmentLength == "" {
		opts.FragmentLength = defaults.FragmentLength
	}
	if opts.FragmentInterval == "" {
		opts.FragmentInterval = defaults.FragmentInterval
	}
	if opts.NoiseType == "" {
		opts.NoiseType = defaults.NoiseType
	}
	if opts.NoisePacket == "" {
		opts.NoisePacket = defaults.NoisePacket
	}
	if opts.NoiseDelay == "" {
		opts.NoiseDelay = defaults.NoiseDelay
	}
	if opts.NoiseApplyTo == "" {
		opts.NoiseApplyTo = defaults.NoiseApplyTo
	}

	out := make(map[string]any, 2)
	if profile.SupportsFragment {
		out["tcp"] = []any{
			map[string]any{
				"type": "fragment",
				"settings": map[string]any{
					"packets": opts.FragmentPackets,
					"length":  opts.FragmentLength,
					"delay":   opts.FragmentInterval,
				},
			},
		}
	}
	if profile.SupportsNoise {
		out["udp"] = []any{
			map[string]any{
				"type": "noise",
				"settings": map[string]any{
					"noise": []any{
						map[string]any{
							"type":    opts.NoiseType,
							"packet":  opts.NoisePacket,
							"delay":   opts.NoiseDelay,
							"applyTo": opts.NoiseApplyTo,
						},
					},
				},
			},
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
