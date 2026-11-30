# Managed native protocols: AnyTLS, Naive, and ShadowTLS

PHOENIX serves **AnyTLS**, **Naive**, and **ShadowTLS v3** through a bundled
sing-box sidecar on the local Linux panel host. These are not Xray inbounds and
do not accept arbitrary sing-box JSON.

## Release and platform contract

- Linux release archives include `bin/sing-box`, built from pinned
  sing-box `v1.14.6` source with
  `with_quic,with_naive_outbound,with_v2ray_api,with_musl`.
- The build is source-hash verified and explicitly enables `v2ray_api`, which
  is absent from the upstream documented default build-tag list but required by
  PHOENIX's loopback-only accounting collector.
- On `amd64`, `386`, `arm64`, and ARMv7, release archives and Docker images
  link the matching pinned musl Cronet archive into `sing-box` for the Naive
  **outbound** implementation. A standalone glibc build instead keeps its
  matching `libcronet.so` beside the executable. ARMv5/ARMv6 and s390x use the
  same managed listener build without that upstream-unsupported client-only
  component; all three managed inbounds and PHOENIX's subscription service
  remain available there.
- Docker images build and include the same pinned feature set for their target
  platform.
- Windows panel builds do not run managed native listeners. The backend rejects
  their creation there rather than storing an inbound that cannot run.
- The sidecar is not a standalone systemd service. PHOENIX starts, validates,
  reloads, and stops it from the normal reconciliation job.

CI builds the pinned sidecar and runs `sing-box check` against generated
AnyTLS, Naive QUIC, and ShadowTLS configuration before a change is accepted.

## Creating an inbound

In **Inbounds → Add inbound**, select one of the native protocols. Their
protocol tab exposes only supported settings:

| Protocol | Managed fields |
| --- | --- |
| AnyTLS | panel/DNS-profile certificate; enabled clients with email and password |
| Naive | panel/DNS-profile certificate; TCP (HTTPS) or UDP (QUIC); enabled clients |
| ShadowTLS | panel/DNS-profile cover certificate; fixed version 3; enabled clients |

A certificate selector can use either the panel certificate or an **enabled DNS
certificate profile** created under Settings. Issue the selected DNS profile's
certificate before enabling the inbound. PHOENIX checks the certificate/key
material during reconciliation and leaves the old working sidecar untouched if
the desired configuration cannot be validated.

Native listeners are local-only. They cannot be assigned to a remote node, and
PHOENIX does not expose Xray stream settings, Xray sniffing, file paths, PEM
contents, arbitrary TLS values, or raw sing-box configuration for them.

Each inbound requires at least one enabled client credential. Quotas,
expiration, device limits, subscription IDs, and other lifecycle metadata stay
in PHOENIX's canonical Client record; the persisted sidecar setting stores only
`email`, `password`, and `enable` for that inbound. Use the **Clients** page to
attach an existing client, change lifecycle metadata, or bulk-manage native
credentials.

## Subscription and share-link behavior

Use the normal subscription endpoint for portable AnyTLS and Naive text links:

- AnyTLS: `anytls://password@host:port#remark`
- Naive TCP: `naive+https://username:password@host:port#remark`
- Naive UDP: `naive+quic://username:password@host:port#remark`

Userinfo is percent-encoded safely. Xray JSON and Clash/Mihomo exports omit all
three native protocols because those formats cannot represent a safe,
complete sidecar profile.

**ShadowTLS has no standalone URI.** It requires an encrypted Shadowsocks
payload chained through a ShadowTLS transport. PHOENIX intentionally suppresses
a misleading one-line ShadowTLS link and emits the atomic Shadowsocks +
ShadowTLS detour pair only in the **sing-box subscription**. Enable the
sing-box subscription endpoint in Settings and give that URL to the client.
The Client Information and QR views label it as `SING-BOX`.

## Operations and diagnostics

The sidecar’s generated configuration and state live below the panel database
directory (normally `/etc/x-ui/sing-box/` and `/etc/x-ui/sing-box-state/`).
They are panel-owned; do not edit them manually.

For a listener that does not start:

1. Confirm the selected certificate/profile is enabled and its `fullchain.pem`
   and `privkey.pem` exist.
2. Confirm the public listener port is free and firewall/provider rules permit
   the selected TCP or UDP transport.
3. Inspect the panel service log: `journalctl -u x-ui -e` (or `phoenix log`).
   Reconciliation errors include `native sidecar` and the sing-box validation
   output.
4. Do not launch a second `sing-box` service against PHOENIX’s managed config.
   Saving an inbound is declarative; reconciliation owns process replacement
   and traffic accounting.

The sidecar API is bound only to loopback and is reserved by PHOENIX. Never use
its port as an inbound listener or expose it through a firewall rule.
