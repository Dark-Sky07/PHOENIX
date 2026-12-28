package smartdns

import (
	"fmt"
	"strings"
)

// GenerateIranRelayScript returns a safe, copyable setup script for an Iran
// Edge/Relay server that forwards sanctioned SNI proxy traffic to the foreign
// PHOENIX Core server over a tunnel IP while hiding the Core server IP.
func GenerateIranRelayScript(cfg *Config) string {
	edgeV4 := "YOUR_IRAN_EDGE_IPV4"
	coreIP := "YOUR_CORE_TUNNEL_IP"
	sniPort := "8443"
	if cfg != nil {
		if cfg.EdgeIPv4 != "" {
			edgeV4 = cfg.EdgeIPv4
		}
		if cfg.CoreTunnelIP != "" {
			coreIP = cfg.CoreTunnelIP
		}
		if cfg.SNIListen != "" {
			if idx := strings.LastIndexByte(cfg.SNIListen, ':'); idx >= 0 && idx+1 < len(cfg.SNIListen) {
				sniPort = cfg.SNIListen[idx+1:]
			}
		}
	}
	lines := []string{
		"#!/usr/bin/env bash",
		"# PHOENIX Smart DNS — Iran Edge Relay Setup (socat TCP forwarder)",
		"# Keeps the foreign Core server IP hidden behind your Iran Edge IP (" + edgeV4 + ").",
		"#",
		"# WARNING: If another service (nginx, Caddy, Xray, or panel) already binds port 443,",
		"# use nginx stream SNI multiplexing or run socat on a dedicated port instead of stopping it.",
		"set -euo pipefail",
		"",
		fmt.Sprintf("CORE_HOST=\"%s\"", coreIP),
		fmt.Sprintf("CORE_SNI_PORT=\"%s\"", sniPort),
		"EDGE_LISTEN_PORT=\"443\" # Change to 8443 if port 443 is already used on this server",
		"",
		"echo \"Checking port ${EDGE_LISTEN_PORT} availability...\"",
		"if ss -tlnp | grep -q \":${EDGE_LISTEN_PORT} \"; then",
		"  echo \"ERROR: Port ${EDGE_LISTEN_PORT} is already in use. Adjust EDGE_LISTEN_PORT or multiplex via nginx stream.\" >&2",
		"  exit 1",
		"fi",
		"",
		"command -v socat >/dev/null 2>&1 || (apt-get update -y && apt-get install -y socat)",
		"",
		"cat >/etc/systemd/system/phoenix-smartdns-relay.service <<EOF",
		"[Unit]",
		"Description=PHOENIX Smart DNS Edge Relay",
		"After=network-online.target",
		"Wants=network-online.target",
		"",
		"[Service]",
		"Type=simple",
		"ExecStart=/usr/bin/socat TCP-LISTEN:${EDGE_LISTEN_PORT},reuseaddr,fork TCP:${CORE_HOST}:${CORE_SNI_PORT},keepalive",
		"Restart=always",
		"RestartSec=2",
		"LimitNOFILE=65535",
		"",
		"[Install]",
		"WantedBy=multi-user.target",
		"EOF",
		"",
		"systemctl daemon-reload",
		"systemctl enable --now phoenix-smartdns-relay.service",
		"systemctl status phoenix-smartdns-relay.service --no-pager",
	}
	if cfg != nil && cfg.DoTEnabled {
		dotPort := "853"
		if cfg.DoTListen != "" {
			if idx := strings.LastIndexByte(cfg.DoTListen, ':'); idx >= 0 && idx+1 < len(cfg.DoTListen) {
				dotPort = cfg.DoTListen[idx+1:]
			}
		}
		lines = append(lines,
			"",
			"# Optional DNS-over-TLS (DoT, RFC 7858) TCP forwarder",
			fmt.Sprintf("CORE_DOT_PORT=\"%s\"", dotPort),
			"EDGE_DOT_PORT=\"853\"",
			"echo \"Checking DoT port ${EDGE_DOT_PORT} availability...\"",
			"if ss -tlnp | grep -q \":${EDGE_DOT_PORT} \"; then",
			"  echo \"WARNING: Port ${EDGE_DOT_PORT} is already in use. Skipping DoT relay service.\" >&2",
			"else",
			"  cat >/etc/systemd/system/phoenix-smartdns-dot-relay.service <<EOF",
			"[Unit]",
			"Description=PHOENIX Smart DNS DoT Edge Relay (RFC 7858)",
			"After=network-online.target",
			"Wants=network-online.target",
			"",
			"[Service]",
			"Type=simple",
			"ExecStart=/usr/bin/socat TCP-LISTEN:${EDGE_DOT_PORT},reuseaddr,fork TCP:${CORE_HOST}:${CORE_DOT_PORT},keepalive",
			"Restart=always",
			"RestartSec=2",
			"LimitNOFILE=65535",
			"",
			"[Install]",
			"WantedBy=multi-user.target",
			"EOF",
			"  systemctl daemon-reload",
			"  systemctl enable --now phoenix-smartdns-dot-relay.service",
			"  systemctl status phoenix-smartdns-dot-relay.service --no-pager",
			"fi",
		)
	}
	return strings.Join(lines, "\n") + "\n"
}
