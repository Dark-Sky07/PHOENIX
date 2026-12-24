# Changelog

All notable changes to **PHOENIX** are documented in this file.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]
### Security
- Add opt-in backward-compatible `PHXB\x01` AES-256-GCM encryption for cloud backups via `PHOENIX_CLOUD_BACKUP_KEY` while preserving legacy unencrypted backup readability, and log prune errors instead of discarding them.
- Add goroutine-free per-IP token-bucket `RateLimitMiddleware` (default 60 req/s, burst 120) returning HTTP 429 with `Retry-After` and amortized stale-bucket cleanup.
- Pin Docker final stage to `alpine:${ALPINE_VERSION}` (default `3.21`), add container `HEALTHCHECK`, and parameterize Postgres credentials in `docker-compose.yml` with backward-compatible defaults (`:-xui`) and healthcheck.

### Fixed
- Guard `OutboundWatchdogService.CheckAndFailover` with an `atomic.Bool` in-flight check (`ErrWatchdogCheckInProgress`) to prevent overlapping failover executions without holding `watchdogMu` across I/O.
- Fix `break` inside `select` in `internal/web/service/check_host.go` using a labeled `pollLoop` so context cancellation stops polling immediately.

### Documentation
- Sync `README.md` and `README.fa_IR.md` baseline from `v5.9.58-phoenix` to `v5.9.97-phoenix` and add this `CHANGELOG.md`.

## [v5.9.97-phoenix] - 2026-12-23
### Fixed
- Parse current X25519 key output in Reality key generation and refresh audited frontend dependencies (`b290e4b`, `78f5032`, `6f24a47`, #130).

## [v5.9.96-phoenix] - 2026-12-20
### Added
- Add strict panel-managed Cloudflare tunnels (`internal/cloudflared`, `d2b3c6a`, #129).

## [v5.9.92-phoenix] - 2026-12-19
### Added
- Add Cloudflare Edge Access alternatives, OpenAPI documentation, and staging verification (#125–#128).

## [v5.9.88-phoenix] - 2026-12-18
### Added
- Add Smart Direct guided safe failover setup, operational controls, and WireGuard egress monitoring (#120).

## [v5.9.87-phoenix] - 2026-12-18
### Changed
- Performance optimizations across WebSocket snapshot coalescing/topic gating, batched IP-limit enforcement, database-paged client filters, and immutable asset caching (#119).

## [v5.9.86-phoenix] - 2026-12-17
### Fixed
- Keep VPS Optimizer actions available after session reauthentication (#118, `671f1d0`).

## [v5.9.85-phoenix] - 2026-12-17
### Fixed
- Reclaim PHOENIX-managed swap cleanly and require live kernel readback for `vm.swappiness` changes (#117, `f4d7440`).

## [v5.9.83-phoenix] - 2026-12-17
### Added
- Durable traffic-accounting recovery for retained TUIC periodic journals (#115, #116).

## [v5.9.80-phoenix] - 2026-12-16
### Added
- Live VPS Optimizer telemetry dashboard with pre-change recovery points and rollback (`0d83f60`).
