# Changelog

All notable changes to **PHOENIX** are documented in this file.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [v7.2.0-phoenix] - 2026-12-25
### Fixed
- **Client Transfer Traffic Preservation (`client_transfer.go`, `ClientTransferModal.tsx`, `clientTransfer.ts`):** Added `ClientTransferTraffic` (`up`, `down`, `lastOnline`, `reset`, `expiryTime`, `total`) to `ClientTransferEntry` so `ExportClients` includes consumed traffic counters from `client_traffics` for every exported client by default, and `ImportClients` restores them automatically after create/update/attach/detach for both newly created and existing clients (with full rollback coverage).
- **Backward Compatibility & Docs (`endpoints.ts`, `openapi.json`, `client_transfer_traffic_test.go`):** Older transfer JSON files without `traffic` continue to import cleanly without modifying destination traffic counters. Updated the import modal notice, API docs, OpenAPI summary, and added unit tests covering export, new-client restore, existing-client restore, and legacy compatibility. `XRAY_VMESS_AEAD_FORCED=false` remains unchanged.

## [v7.1.0-phoenix] - 2026-12-25
### Added
- **Live ISP Health Sampling (`web.go`, `isp_monitor.go`):** Added a lightweight, privacy-preserving Gin middleware that measures real HTTP latency and 5xx/error rates and calls `DefaultISPMonitor.RecordSample(...)` using non-PII bucket labels (`X-ISP`, `CF-IPCountry`, or route group), skipping `/isp-stats` itself to prevent feedback skew.
- **Persistent ISP Health Settings & API (`setting.go`, `server.go`, `endpoints.ts`):** Added backward-compatible key/value settings (`enabled`, `minSamples`, `maxErrorRatePct`, `maxAvgLatencyMs`, `alertCooldownMin`, `notifyEnabled`) with safe defaults (`notifyEnabled: false`), replaced hardcoded thresholds in `getISPStats`, and added `POST /panel/api/server/isp-config` and `POST /panel/api/server/isp-stats/reset`.
- **Cooldown-Filtered Telegram Alert Dispatch (`isp_monitor.go`):** Wired threshold breaches to send deduplicated, cooldown-gated alerts asynchronously via the configured Telegram Bot API when `notifyEnabled` is enabled, with a 5s timeout and no token leakage.
- **ISP Health Settings UI (`ISPHealthCard.tsx`):** Added an inline Ember Settings modal (with Reset Stats confirmation) and privacy-preserving subtitle right on `ISPHealthCard`, plus symmetric `ispHealth` translation keys across `en-US.json`, `fa-IR.json`, and `ckb-IQ.json`. Added unit tests in `isp_monitor_test.go`. `XRAY_VMESS_AEAD_FORCED=false` remains unchanged.

## [v7.0.0-phoenix] - 2026-12-25
### Added
- **Unified Ember Telemetry Ant Design v6 Design System (`theme.css`, `useTheme.tsx`, `page-shell.css`, `page-cards.css`):** Extended cohesive Obsidian OLED (`ultra-dark`, `#040406`), Ember Graphite (`dark`, `#14151b`), and Ivory Daylight (`light`, `#f6f1e9`) glass tokens, hairline table dividers, uppercase table headers, `tabular-nums`, gradient primary buttons with ember glow, frosted modals/drawers, crisp alerts, segmented controls, and pill pagination across all 17 page directories (including Commercial, Portal, Checkout, and Sub).
- **Zero-Duplication Overview Architecture (`IndexPage.tsx`, `IndexPage.css`):** Consolidated system telemetry so CPU, Memory, Upload/s, Download/s, TCP/UDP, Uptime, Swap, and Storage each appear **once** on Overview. Removed duplicate CPU/RAM `ResourceTile` cards, removed redundant `NetworkPanel` (keeping System History via Quick Actions / waveform header), and collapsed the 5 stacked `InfoCard` blocks into one balanced 4-column Bento grid (**Swap & Storage**, **Services Control**, **Quick Actions 2×3**, and **Host & Panel Info**) with `cpuDetails` tucked into a hover `<Tooltip>`.
- **Slim Floating Icon Dock Default (`AppSidebar.tsx`, `AppSidebar.css`):** Defaulted desktop sidebar to the compact floating icon dock (`collapsed: true` when no saved preference exists, `24px` radius) with the expand toggle preserved for full labels.
- **Clients Card View Clarity (`ClientsPage.css`):** Removed nested box chrome behind the centered `116px` SVG traffic ring and upgraded avatars to `40px` amber-ringed badges with ember-glow active/hover borders.
- **Sales Bot, Commercial & Remaining Pages Parity (`SalesBotPage.css`, `CommercialPage.tsx`, `InboundList.css`, `SettingsPage.css`, `LoginPage.css`, `ResellersPage.css`, `GroupsPage.css`, `NodeList.css`, `XrayPage.css`, `VPSOptimizerPage.css`, `ApiDocsPage.css`):** Converted Sales Bot tabs to clean wrapped pill tabs (no `...` overflow at `1280px`), replaced deprecated AntD v6 `bodyStyle` with `styles={{ body: ... }}` in `CommercialPage.tsx`, and added Ember `tabular-nums` parity across remaining admin pages.
- **i18n & Safety:** Symmetric `heroLiveLabel`, `quickActions`, and `hostInfo` keys across `en-US.json`, `fa-IR.json`, and `ckb-IQ.json`. All routes, menus, tabs, modals, APIs, RTL/LTR BiDi `.phoenix-ltr` isolation, and `XRAY_VMESS_AEAD_FORCED=false` remain completely intact.

## [v6.8.0-phoenix] - 2026-12-25
### Added
- **Floating Top Pill Bar (`IndexPage.tsx`, `IndexPage.css`):** Added a translucent top command bar matching the Ember Telemetry dashboard mockup with the `PHOENIX` identity, live `Operational` status pill, centered `Search or Ctrl+K...` command trigger (`⌘K`), and version/Xray badges.
- **Hero Waveform & Segmented CPU Meter (`IndexPage.tsx`, `IndexPage.css`):** Replaced the small side sparkline with a split two-column hero layout featuring a prominent `156px`-tall glowing amber area waveform (`BANDWIDTH THROUGHPUT`) with peak markers on the start side and hairline-separated tabular telemetry rows with a 20-segment vertical ember CPU bar on the end side.
- **Clients Quick-Filter Pills & Centered Traffic Rings (`ClientsPage.tsx`, `ClientsPage.css`):** Added a horizontal quick-filter pill bar (`All`, `Active`, `Expiring`, `Depleted`, `Disabled`) wired to the existing `filters` state, and upgraded Card View traffic rings from `50px` side arcs to large `116px` centered circular SVG rings displaying bold tabular used/total GB readouts inside.

### Fixed
- **Sidebar Theme-Switch Flash (`AppSidebar.css`):** Replaced `transition: all ... !important` with layout-only width transitions so `data-theme-switching="true"` suppresses background/text flashes cleanly across `ultra-dark`, `dark`, and `light`.
- **Clients Toggle & Table Overflow (`ClientsPage.css`):** Snapped segmented view-toggle transitions and ensured horizontal scroll safety so the traffic column never clips at `1280px`.
- **Sales Bot & Commercial BiDi Polish (`SalesBotPage.tsx`, `CommercialPage.tsx`):** Unified `.toLocaleString()` formatting across all 6 Sales Bot stat cards, isolated the bot token input with `.phoenix-ltr`, and set `dir="ltr"` with clean top padding on the English-only Commercial control plane to prevent period inversion and eyebrow/subtitle clipping. `XRAY_VMESS_AEAD_FORCED=false` remains unchanged.

## [v6.7.0-phoenix] - 2026-12-25
### Added
- **Ember Telemetry Three-Theme System:** Refreshed `theme.css` and `useTheme.tsx` with three unmistakably distinct palettes: Default Dark (**Ember Graphite**, `#14151b` / `#1c1f29` / `#2b2f3f` / `#e85002`), Ultra Dark (**Obsidian OLED**, `#040406` / `#0b0c10` / `#1c1e26` / `#ff6a1a`), and Light (**Ivory Daylight**, `#f6f1e9` / `#ffffff` / `#e3dbd0` / `#d9480f`). Preserved atomic `ThemeMode`, flash-free `data-theme-switching="true"` transitions, and cross-tab `storage` sync.
- **Floating Glass Dock & Pill Command Trigger:** Restyled the sidebar (`AppSidebar.css`, `AppSidebar.tsx`) into a floating rounded frosted-glass dock using RTL/LTR logical properties, and added a sleek `Search or Ctrl+K...` pill trigger wired directly to the existing `CommandPalette`.
- **Ember Pulse Hero Bento Dashboard:** Enhanced `IndexPage.tsx` and `IndexPage.css` with a glowing Bento hero header featuring live service status pills, `tabular-nums` monospace KPI readouts (`dir="ltr"`), and a live throughput `Sparkline`, keeping every existing dashboard card and widget intact.
- **Clients Card-View Toggle (`Cards | Table`):** Added a `Segmented` view toggle persisted in `localStorage` (`clientsViewMode`) in `ClientsPage.tsx` and `ClientsPage.css`. Preserved the full Table view and added a responsive frosted-glass Card Grid (`3` cols desktop, `2` tablet, `1` mobile) with user initial avatars, protocol pills, circular SVG traffic progress arcs, expiry badges, and quick QR / Copy Link / Info actions.
- **Global Ember Polish & i18n:** Cascaded hairline card borders, ember hover highlights, and `tabular-nums` across `page-cards.css`, `InboundList.css`, `SalesBotPage.css`, and `LoginPage.css`, and added symmetric `commandPalette.triggerPlaceholder`, `pages.clients.viewCards`, `pages.clients.viewTable`, and `pages.index.heroPulse` keys across `en-US.json`, `fa-IR.json`, and `ckb-IQ.json`. `XRAY_VMESS_AEAD_FORCED=false` remains unchanged.

## [v6.6.1-phoenix] - 2026-12-25
### Fixed
- **Dashboard Layout & Overflow:** Enabled wrapping on Xray service row actions (`ServicePanel.css`) so buttons never spill over the running status pill or adjacent Network card; constrained `AccountingSafetyPanel` status tags inside their column with RTL-aware `inset-inline-start` accent bar and widened tablet/desktop wrapping breakpoint; allowed `ResourceTile` and `NetworkPanel` readouts to wrap cleanly without mid-unit ellipsis; and balanced the 5-card `dash-info` row at `<= 1400px` into a clean 3+2 grid with no empty slot.
- **Global BiDi / RTL Isolation:** Added a reusable `.phoenix-ltr` (`direction: ltr; unicode-bidi: isolate`) utility class in `utils.css` and applied it across numeric/unit readouts, CPU frequencies, memory/disk captions, network speeds and totals, client/inbound traffic cells, IP addresses, version badges, support handles, card placeholders, and webhook URLs.
- **Theme-Switch Flash:** Added synchronous transition suppression (`data-theme-switching="true"` via `requestAnimationFrame` + 60ms timeout) in `useTheme.tsx` and `theme.css` so Light, Dark, and Ultra Dark surfaces repaint in the same frame with zero contrast flash.
- **Sidebar & Scrollbar Polish:** Clipped/hid the brand wordmark cleanly when collapsing, converted collapsed group headers to crisp hairline dividers, added bottom scroll padding so the last nav icon never clips, assigned distinct icons to Resellers (`ShopOutlined`), Commercial (`CreditCardOutlined`), and Sales Bot (`RobotOutlined`), and raised scrollbar thumb contrast on dark and ultra-dark themes.
- **i18n Completeness & Empty States:** Added `menu.commercial`, `menu.salesBot`, `salesbot.tables.empty`, and missing Persian/Kurdish `pages.index.amneziawgLogs` and `pages.index.accountingSafetyPolling*` entries across `en-US.json`, `fa-IR.json`, and `ckb-IQ.json`; localized `salesbot.eyebrow`; standardized Latin numerals inside `salesbot.reports.summary`; and wired localized empty states onto all 7 `SalesBotPage` tables.
- **Clients, Inbounds & Sales Bot Polish:** Balanced 6-card stat grids (`.clients-stats`, `.salesbot-stats`) to 3 columns on desktop (`>= 1440px`: 6 columns, `<= 768px`: 2 columns); tightened `Clients` and `Inbounds` table columns/padding with `scroll={{ x: 'max-content' }}`, `fit-content` owner/group tags, non-wrapping inbound client-count pills, and wrapping `inbounds-updown` stat readout; added `.salesbot-page .content-area` padding across all breakpoints in `page-shell.css`; and added `SalesBotPage.css` with full-width LTR monospace webhook rows, RTL-safe 10-tab stacking/ink-bar styling, and responsive mobile rules. `XRAY_VMESS_AEAD_FORCED=false` remains unchanged.

## [v6.6.0-phoenix] - 2026-12-25
### Added
- **Sorani Kurdish (`ckb-IQ`, RTL) Full Localization:** Added `internal/web/translation/ckb-IQ.json` with exact key and `{placeholder}` parity against `en-US.json` (2,904 leaf keys), registered `ckb-IQ` (`کوردی سۆرانی`) in `LanguageManager.supportedLanguages` (with `ckb`/`ku` browser-language detection), and confirmed `RTL_PREFIXES` support in `frontend/src/i18n/react.ts`.
- **Sorani Kurdish Sales Bot Support:** Added `'ckb'` to `NormalizeBotLanguage`, localized `BuildMainMenuKeyboardForLang`, `BuildAdminOrderKeyboardForLang`, and `RenderTemplate` Sorani defaults (`DefaultWelcomeTemplateCKB`, `DefaultRulesTemplateCKB`, `DefaultFooterTemplateCKB`), added the `ckb` option to `SalesBotPage.tsx` (with `salesbot.connection.langCkb` in `en-US.json`, `fa-IR.json`, and `ckb-IQ.json`), and extended `TestBotLanguageSelectionAndTemplates` to cover `'ckb'`. Default `botLanguage` remains `'fa'` and `XRAY_VMESS_AEAD_FORCED=false` is unchanged.

## [v6.5.3-phoenix] - 2026-12-25
### Added
- **Sales Bot & ISP Health i18n (`en-US` & `fa-IR`):** Added symmetric `salesbot` (182 keys) and `ispHealth` (9 keys) namespaces to `internal/web/translation/en-US.json` and `fa-IR.json`, and replaced all hardcoded strings in `SalesBotPage.tsx` and `ISPHealthCard.tsx` with `t(...)` lookups.
- **Per-Reseller Bot Language Setting:** Added backward-compatible `botLanguage` (`'fa' | 'en'`, default `'fa'`) to `ResellerBotConfig`, `SaveConfigInput`, and the Bot Connection tab in `SalesBotPage.tsx`, plus localized `BuildMainMenuKeyboardForLang`, `BuildAdminOrderKeyboardForLang`, and `RenderTemplate` English/Persian defaults with unit tests.

### Fixed
- **Vitest Teardown Flake:** Updated `afterEach` in `traffic-peer-modal.test.tsx` to run `cleanup()` and drain dual `setImmediate` + `setTimeout(0)` ticks inside `act(...)` to prevent post-teardown `ReferenceError: window is not defined`.

## [v6.5.2-phoenix] - 2026-12-25
### Fixed
- **Theme Switching Reliability:** Replaced split `isDark`/`isUltra` state mutations in `useTheme.tsx` with an atomic `ThemeMode` (`light` | `dark` | `ultra`), enforced `data-theme="ultra-dark"` only when `isDark && isUltra`, switched `document.body` and `#message` updates to `classList.toggle`, added cross-tab `storage` event syncing, and added a 600ms safety timeout with `{ once: true }` listeners in `pauseAnimationsUntilLeave`.
- **Root ConfigProvider Theme:** Hoisted `theme={antdThemeConfig}` into `main.tsx`'s root `ConfigProvider` so portals, messages, and pages without a page-level provider (e.g., `CheckoutPage`) track theme changes consistently.
- **Theme Call Sites & SalesBot Classes:** Updated `CommandPalette.tsx`, `AppSidebar.tsx`, and `LoginPage.tsx` to use the atomic `setThemeMode`/`cycleTheme` helpers, and aligned `SalesBotPage.tsx` root classes to `is-dark` / `is-ultra`.
- **Flaky Frontend Test Teardown:** Added `afterEach` `cleanup()` + `act` flush in `traffic-peer-modal.test.tsx` to prevent `ReferenceError: window is not defined` after `jsdom` teardown.

## [v6.5.1-phoenix] - 2026-12-25
### Fixed
- **RTL/LTR & AntD Direction:** Automatically sync `document.documentElement.dir` (`rtl` for `fa`/`ar`/`he`/`ur`/`ckb` locales, `ltr` otherwise) with `i18next.language` and pass `direction` to Ant Design's root `ConfigProvider`.
- **Login UX Polish:** Added clear required-field validation messages for empty username/password, kept credential inputs `dir="ltr"`, stabilized the greeting headline, and eliminated the mid-transition contrast flash during Light/Dark theme toggles.
- **Sidebar Typography:** Switched `AppSidebar.css` to `var(--font-sans)` so Persian sidebar items render in `Vazirmatn Variable`.
- **SalesBot & ISP Health Mobile Polish:** Added `.salesbot-page` to `page-shell.css` and `page-cards.css`, added `dir="ltr"` + monospace font to webhook URLs, added `scroll={{ x: 'max-content' }}` to `SalesBotPage` and `ISPHealthCard` tables, and switched `ISPHealthCard` badge colors to `var(--phoenix-error)` / `var(--phoenix-success)`.


## [v6.5.0-phoenix] - 2026-12-25
### Added
- **Renewal, Retention & My Services:** Added deduplicated expiry/traffic warning logs (`SalesNotificationLog`), one-click renewal (`POST /panel/api/salesbot/orders/renew`), extra traffic/day top-ups (`POST /panel/api/salesbot/orders/topup`), and `GET /panel/api/salesbot/my-services`.
- **End-to-End Payments & Card-to-Card:** Encrypted Zarinpal/Crypto secrets via `PHOENIX_SALESBOT_KEY`, live idempotent webhook route (`POST /panel/api/salesbot/payments/webhook/:provider`), and Card-to-Card receipt submission (`POST /panel/api/salesbot/orders/:id/receipt`).
- **Support Tickets, Forced Channel Join & Custom Templates:** Added `SalesSupportTicket` (`/tickets`, `/tickets/:id/reply`), forced channel join gate, and customizable Persian welcome/rules/footer templates.
- **Financial Reporting & Ledger:** Added daily/monthly/per-plan financial summary (`GET /panel/api/salesbot/reports/financial`) and paginated wallet transaction ledger (`GET /panel/api/salesbot/wallet/ledger`).
- **Beginner-Friendly Persian SalesBot UI:** Redesigned `SalesBotPage.tsx` with clear non-technical Persian labels, helper text under every field, status badges (`آماده` / `تنظیم نشده` / `آزمایشی`), and copyable webhook URLs while keeping all menus accessible.


## [v6.4.0-phoenix] - 2026-12-25
### Added
- **Payment Gateway Adapters:** Opt-in Zarinpal v4 (`payment_zarinpal.go`, sandbox support), Telegram Stars `XTR` (`payment_stars.go`, invoice builder + pre-checkout/successful payment verifiers), NOWPayments / generic crypto webhook (`payment_crypto.go`, constant-time HMAC-SHA512/256), and thread-safe `PaymentProviderRegistry` with `httptest` unit tests.
- **ISP Health Monitor API & Widget:** Added read-only `GET /panel/api/server/isp-stats` backed by `service.DefaultISPMonitor` (synced in `endpoints.ts` and `openapi.json`) and a privacy-preserving `ISPHealthCard` dashboard widget (latency, error rate, alert badges — zero PII/IPs).
- **HWID Device Manager UI:** Added Ban (with optional reason), Unban, and Reset All actions directly inside `ClientInfoModal` wired to `/panel/api/clients/devices/:email/{ban,unban,reset}`.
- **Docs Sync:** Updated `README.md`, `README.fa_IR.md`, and `CHANGELOG.md` to reflect `v6.0.0-phoenix` through `v6.4.0-phoenix`.

## [v6.3.0-phoenix] - 2026-12-25
### Added
- **Reseller Sales Bot Phase 2:** Added reseller-scoped `SalesDiscountCode` (atomic transactional redemption), Referral System (self-referral rejection & idempotent first-paid-order reward), `SalesBroadcast` (cancellable rate-limited sender), pluggable `PaymentProvider` interface with HMAC-SHA256 verification and `PaymentWebhookEvent` dedup, Bale sales bot mirror (`BaleSalesAdapter`), React/AntD `SalesBotPage` at `/salesbot`, 22/22 OpenAPI parity, and `phase2_test.go`.

## [v6.2.0-phoenix] - 2026-12-25
### Added
- **Reseller Sales Bot Phase 1:** Added 5 additive DB models (`ResellerBotConfig`, `SalesPlan`, `SalesCustomer`, `SalesOrder`, `SalesWalletTx`), AES-256-GCM bot token encryption (`PHOENIX_SALESBOT_KEY`), strict tenant isolation, atomic wallet ledger, free trial claim guard, per-reseller `BotManager`, and 12 `/panel/api/salesbot/*` REST routes.

## [v6.1.0-phoenix] - 2026-12-24
### Added
- HWID device bans, unbans, fingerprints, and reset endpoints; `Finalmask` (`udphop`/`xDNS`/`xICMP`) + safe Lua; privacy-preserving ISP health monitor & Bale alerts; smart `User-Agent` subscriptions with opt-in Fragment/Noise; `fail-fast: false` on release Linux build matrix.

## [v6.0.0-phoenix] - 2026-12-24
### Added
- Universal install/update resilience (Iran/restricted-network friendly mirrors, IPv4 fallback), security hardening, and clean `PHOENIX` identity baseline.

### Security
- Add opt-in backward-compatible `PHXB\x01` AES-256-GCM encryption for cloud backups via `PHOENIX_CLOUD_BACKUP_KEY` while preserving legacy unencrypted backup readability, and log prune errors instead of discarding them.
- Add goroutine-free per-IP token-bucket `RateLimitMiddleware` (default 60 req/s, burst 120) returning HTTP 429 with `Retry-After` and amortized stale-bucket cleanup.
- Pin Docker final stage to `alpine:${ALPINE_VERSION}` (default `3.21`), add container `HEALTHCHECK`, and parameterize Postgres credentials in `docker-compose.yml` with backward-compatible defaults (`:-xui`) and healthcheck.
- Harden admin RBAC to fail closed on unknown non-empty roles, empty/unparseable admin permission lists, and fallback permission checks while preserving legacy empty-role primary admins; require minimum 8-character passwords on secondary admin create/update only.
- Switch API token `permissionForRequest` matching from substring (`strings.Contains`) to route-prefix matching via `apiRoutePath` so path parameters cannot misclassify routes.
- Restrict generated Xray config (`0600`) and SQLite dump (`0o600`) file permissions to owner read/write only.
- Harden `.github/workflows/claude-issue-bot.yml`: remove `allowed_non_write_users: "*"`, cap `--max-turns` to `20`, restrict `gh` tool permissions, and pass issue metadata via environment variables instead of raw prompt interpolation.
- Add `.gitleaksignore` entry for the superseded deterministic hex test fixture in commit `6d31d58` (already replaced at HEAD by runtime `strings.Repeat`).

### Fixed
- Guard `OutboundWatchdogService.CheckAndFailover` with an `atomic.Bool` in-flight check (`ErrWatchdogCheckInProgress`) to prevent overlapping failover executions without holding `watchdogMu` across I/O.
- Fix `break` inside `select` in `internal/web/service/check_host.go` using a labeled `pollLoop` so context cancellation stops polling immediately.
- Guard `message.From` and `query.Message` against nil in Telegram bot router, acquire `messageWorkerPool` before spawning goroutines to bound concurrency, and log long-polling/handler startup errors.
- Add a 5-second gRPC context timeout to `XrayAPI.AddUser` `AlterInbound` calls (matching `RemoveUserContext`).
- Replace `panic(err)` setting helpers in `LdapSyncJob` with logged warnings and zero-value fallbacks.

### Documentation
- Sync `README.md` and `README.fa_IR.md` baseline from `v5.9.58-phoenix` to `v5.9.97-phoenix` and add this `CHANGELOG.md`.
### Notes
- Kept `XRAY_VMESS_AEAD_FORCED=false` unchanged in `phoenix.service.debian` to preserve full backward compatibility with legacy VMess clients on existing live servers.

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
