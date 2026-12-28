export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE' | 'WS';
export type ParamLocation =
  | 'path'
  | 'query'
  | 'header'
  | 'body'
  | 'body (form)'
  | 'body (json)'
  | 'body (multipart)';
export type ParamType =
  | 'string'
  | 'string[]'
  | 'integer'
  | 'integer[]'
  | 'number'
  | 'boolean'
  | 'object'
  | 'object[]'
  | 'array'
  | 'file';

export interface EndpointParam {
  name: string;
  in: ParamLocation;
  type: ParamType;
  desc?: string;
  optional?: boolean;
  defaultValue?: string | number | boolean;
}

export interface Endpoint {
  method: HttpMethod;
  path: string;
  summary: string;
  description?: string;
  deprecated?: boolean;
  params?: EndpointParam[];
  body?: string;
  response?: string;
  errorResponse?: string;
  errorStatus?: number;
  responseSchema?: string;
  responseSchemaArray?: boolean;
}

export interface SubscriptionHeader {
  name: string;
  desc: string;
}

export interface Section {
  id: string;
  title: string;
  description?: string;
  subHeader?: SubscriptionHeader[];
  endpoints: Endpoint[];
}

export const sections: readonly Section[] = [
  {
    id: 'authentication',
    title: 'Authentication',
    description:
      'Two authentication modes are supported. UI sessions use a cookie set by the login endpoint. Programmatic clients (bots, scripts, remote panels) authenticate with a Bearer token taken from Settings → Security → API Token. Both work for routine endpoints under /panel/api/*. High-impact operations deliberately require an interactive superadmin browser session and refuse Bearer tokens: API-token/admin-account management, certificate issuance, database export or restore, external backups, audit-log erasure, accounting reconciliation repair, and OpenVPN revocation.',
    endpoints: [
      {
        method: 'POST',
        path: '/login',
        summary: 'Authenticate with username + password and receive a session cookie. Required before any cookie-based API call.',
        params: [
          { name: 'username', in: 'body', type: 'string', desc: 'Panel admin username.' },
          { name: 'password', in: 'body', type: 'string', desc: 'Panel admin password.' },
          { name: 'twoFactorCode', in: 'body', type: 'string', desc: 'OTP code when 2FA is enabled. Omit otherwise.' },
        ],
        body: '{\n  "username": "admin",\n  "password": "admin",\n  "twoFactorCode": "123456"\n}',
        response:
          '{\n  "success": true,\n  "msg": "Logged in successfully"\n}',
        errorResponse:
          '{\n  "success": false,\n  "msg": "Wrong username or password"\n}',
      },
      {
        method: 'POST',
        path: '/logout',
        summary: 'Clear the session cookie. Requires the CSRF header for browser sessions.',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'GET',
        path: '/csrf-token',
        summary: 'Mint a CSRF token for the current session. The SPA replays it in the X-CSRF-Token header on unsafe requests. Bearer-token callers can skip this — the middleware short-circuits CSRF for authenticated API requests.',
        response:
          '{\n  "success": true,\n  "obj": "csrf-token-string"\n}',
      },
      {
        method: 'POST',
        path: '/getTwoFactorEnable',
        summary: 'Returns whether 2FA is enabled on the panel — used by the login page to decide whether to show the OTP field.',
        response: '{\n  "success": true,\n  "obj": false\n}',
      },
    ],
  },

  {
    id: 'customer-portal',
    title: 'Customer Portal foundation',
    description: 'The public customer portal has a separate opaque cookie and account store; it never accepts panel or reseller sessions. Passwords are bcrypt hashes, sessions are server-side digest records, and logout needs the one-time CSRF value returned at login or registration.',
    endpoints: [
      {
        method: 'GET',
        path: '/api/portal/catalog',
        summary: 'List active, fixed-price customer products. Product availability is curated by the panel; responses contain no administrator or template secrets.',
      },
      {
        method: 'POST',
        path: '/api/portal/register',
        summary: 'Create a separate customer account and start a portal session. Requires an email and a 12–128 character password. The response returns a CSRF token only to the newly authenticated browser.',
        body: '{\n  "email": "customer@example.com",\n  "password": "a-long-unique-password"\n}',
      },
      {
        method: 'POST',
        path: '/api/portal/login',
        summary: 'Authenticate a customer account and issue the portal-only HttpOnly cookie. Invalid credentials are deliberately indistinguishable.',
        body: '{\n  "email": "customer@example.com",\n  "password": "a-long-unique-password"\n}',
      },
      {
        method: 'GET',
        path: '/api/portal/me',
        summary: 'Return the logged-in customer identity and rotate a fresh portal CSRF token after a page reload. It does not expose password hashes, panel authority, or service secrets.',
      },
      {
        method: 'POST',
        path: '/api/portal/orders',
        summary: 'Create a fixed-price order for one active catalogue product. Requires the portal session, same-origin request and X-Phoenix-Customer-CSRF. The response contains only the payment handoff details and immutable customer order ID.',
        body: '{\n  "productId": 1\n}',
      },
      {
        method: 'GET',
        path: '/api/portal/orders',
        summary: 'List the authenticated customer’s own recent orders and fulfillment state. No other customer order can be queried through this endpoint.',
      },
      { method: 'GET', path: '/api/portal/receipts', summary: 'List the authenticated customer’s payment receipts. Receipts are payment evidence, not tax invoices, and never expose another customer’s data.' },
      { method: 'GET', path: '/api/portal/support', summary: 'List only the authenticated customer’s support threads.' },
      { method: 'POST', path: '/api/portal/support', summary: 'Open a customer-owned support thread. Requires same-origin request and X-Phoenix-Customer-CSRF.', body: '{\n  "subject": "Need help",\n  "message": "Please help with my service."\n}' },
      { method: 'GET', path: '/api/portal/support/:id', summary: 'Read one support thread only when it belongs to the current customer.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'POST', path: '/api/portal/support/:id/reply', summary: 'Reply to an open customer-owned support thread. Requires same-origin request and X-Phoenix-Customer-CSRF.', params: [{ name: 'id', in: 'path', type: 'integer' }], body: '{\n  "message": "Thank you."\n}' },
      {
        method: 'GET',
        path: '/api/portal/services',
        summary: 'List only the authenticated customer’s provisioned services and their non-secret lifecycle state. Connection credentials are deliberately absent.',
      },
      {
        method: 'GET',
        path: '/api/portal/services/:id/links',
        summary: 'Reveal connection links only for one active service owned by the authenticated customer. These links are credentials: do not share or store them in notifications.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Customer service ID.' }],
      },
      {
        method: 'GET',
        path: '/api/portal/notifications/endpoints',
        summary: 'List only the current customer’s notification destinations. Encrypted addresses and verification secrets are never returned.',
      },
      {
        method: 'POST',
        path: '/api/portal/notifications/endpoints',
        summary: 'Add a disabled Email, Telegram chat ID, or E.164 SMS destination and queue a short-lived verification proof. Requires the customer CSRF header and same-origin request.',
        body: '{\n  "channel": "email",\n  "address": "customer@example.com"\n}',
      },
      {
        method: 'POST',
        path: '/api/portal/notifications/endpoints/:id/verify',
        summary: 'Confirm control of a destination using its six-digit, 15-minute verification proof. Five invalid attempts expire the proof.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Notification destination ID.' }],
        body: '{\n  "code": "123456"\n}',
      },
      {
        method: 'POST',
        path: '/api/portal/notifications/endpoints/:id/delete',
        summary: 'Remove one customer-owned notification destination and its delivery history. Requires the customer CSRF header and same-origin request.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Notification destination ID.' }],
      },
      {
        method: 'GET',
        path: '/api/portal/notifications/deliveries',
        summary: 'List delivery state for the current customer only. Notification bodies and destination addresses are intentionally not exposed.',
      },
      {
        method: 'POST',
        path: '/api/portal/logout',
        summary: 'Revoke the active portal session. Requires X-Phoenix-Customer-CSRF and rejects a mismatched Origin header.',
        params: [{ name: 'X-Phoenix-Customer-CSRF', in: 'header', type: 'string', desc: 'CSRF token returned during portal login or registration.' }],
      },
    ],
  },


  {
    id: 'commercial-admin',
    title: 'Commercial administration',
    description: 'Administrator control plane for the curated customer catalogue, fulfillment review, fixed notifier adapters, and signed declarative addon catalog. Mutations require an interactive superadmin browser session; notifier credentials are encrypted and never returned.',
    endpoints: [
      { method: 'GET', path: '/panel/api/commercial/products', summary: 'List all customer shop products, including inactive products.' },
      { method: 'POST', path: '/panel/api/commercial/products', summary: 'Create a fixed-price customer product from a reviewed template. Interactive superadmin required.', body: '{\n  "slug": "starter-30",\n  "name": "Starter",\n  "templateId": 1,\n  "currency": "USD",\n  "amountMinor": 1299,\n  "active": true\n}' },
      { method: 'POST', path: '/panel/api/commercial/products/:id', summary: 'Update one curated product. Existing orders retain their immutable snapshot. Interactive superadmin required.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'GET', path: '/panel/api/commercial/orders', summary: 'List customer shop order operations without exposing snapshots or customer session data.' },
      { method: 'GET', path: '/panel/api/commercial/fulfillment/issues', summary: 'List orders whose runtime/SQL provisioning outcome requires operator reconciliation.' },
      { method: 'GET', path: '/panel/api/commercial/notifier/providers', summary: 'List fixed Email, Telegram, and SMS adapter state. Secrets are never returned.' },
      { method: 'POST', path: '/panel/api/commercial/notifier/providers/:channel', summary: 'Configure one closed notifier adapter (email SMTP TLS/STARTTLS, Telegram Bot API, or Twilio SMS). Recent interactive superadmin authentication required.', params: [{ name: 'channel', in: 'path', type: 'string', desc: 'email, telegram, or sms.' }] },
      { method: 'GET', path: '/panel/api/commercial/addons/publishers', summary: 'List curated addon publisher trust anchors.' },
      { method: 'POST', path: '/panel/api/commercial/addons/publishers', summary: 'Register a publisher Ed25519 public key. Private keys are never accepted. Interactive superadmin required.' },
      { method: 'POST', path: '/panel/api/commercial/addons/publishers/:id/enabled', summary: 'Explicitly approve or revoke a publisher before releases are accepted. Interactive superadmin required.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'GET', path: '/panel/api/commercial/addons/releases', summary: 'List signed declarative addon releases; executable artifacts and URLs are not part of the model.' },
      { method: 'POST', path: '/panel/api/commercial/addons/releases', summary: 'Publish a canonical signed declarative addon manifest from an approved publisher. Interactive superadmin required.' },
      { method: 'GET', path: '/panel/api/commercial/addons/installations', summary: 'List explicit addon approval records.' },
      { method: 'POST', path: '/panel/api/commercial/addons/releases/:id/installation', summary: 'Enable or disable a signed published addon record. This never executes addon code. Interactive superadmin required.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'GET', path: '/panel/api/commercial/support', summary: 'List customer support-thread metadata for operator triage.' },
      { method: 'GET', path: '/panel/api/commercial/support/:id', summary: 'Read one customer support conversation before responding. Interactive superadmin required; customer message content is never sent through notifier deliveries.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'POST', path: '/panel/api/commercial/support/:id/reply', summary: 'Reply to a customer support thread and queue a generic portal notification. Interactive superadmin required.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
      { method: 'POST', path: '/panel/api/commercial/support/:id/close', summary: 'Close a customer support thread. Interactive superadmin required.', params: [{ name: 'id', in: 'path', type: 'integer' }] },
    ],
  },

  {
    id: 'bootstrap-security',
    title: 'Bootstrap and session security',
    description: 'Fresh panels have no shared credential. The local operator reads the short-lived setup token from the protected server file and enters it in the setup form. Setup tokens are never returned by an API or placed in a URL.',
    endpoints: [
      { method: 'GET', path: '/setup', summary: 'Render the first-administrator setup form only while no administrator exists.' },
      { method: 'POST', path: '/setup', summary: 'Atomically consume the one-time local setup token and create the first superadmin. The form accepts token, username, password, and confirmPassword.' },
      { method: 'POST', path: '/reauth', summary: 'Reconfirm the current browser session with password and, when enabled, TOTP or a single-use recovery code. Renews the short recent-authentication proof; bearer tokens are refused.' },
    ],
  },

  {
    id: 'inbounds',
    title: 'Inbounds',
    description:
      'Manage inbound configurations and their clients. All endpoints live under /panel/api/inbounds and require a logged-in session or Bearer token. Link-generating endpoints honour forwarded headers only when the request comes from a configured trusted proxy.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/inbounds/list',
        summary: 'List every inbound owned by the authenticated user, including each inbound’s clientStats traffic counters. settings, streamSettings, and sniffing are returned as nested JSON objects (no escaped strings); legacy callers that send them back as JSON-encoded strings are still accepted on write.',
        responseSchema: 'Inbound',
        responseSchemaArray: true,
      },
      {
        method: 'GET',
        path: '/panel/api/inbounds/list/slim',
        summary: 'Same shape as /list but with settings.clients[] stripped down to {email, enable, comment} and ClientStats not enriched with UUID/SubId. Use this for list pages; fetch /get/:id when you need the full per-client payload (uuid, password, flow, ...).',
        response:
          '{\n  "success": true,\n  "obj": [\n    {\n      "id": 1,\n      "remark": "VLESS-443",\n      "settings": {\n        "clients": [\n          { "email": "alice", "enable": true }\n        ],\n        "decryption": "none"\n      },\n      "clientStats": []\n    }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/inbounds/options',
        summary: 'Lightweight picker projection of the authenticated user’s inbounds. Returns id, remark, tag, protocol, port, a server-computed tlsFlowCapable flag (true for VLESS on TCP with tls or reality, or on XHTTP with VLESS encryption / vlessenc enabled), and ssMethod (the Shadowsocks cipher, empty for non-Shadowsocks inbounds — used by the client UI to generate a valid Shadowsocks 2022 PSK). Use this for dropdowns and attach pickers — it skips settings, streamSettings, and clientStats so the payload stays small even on panels with thousands of clients.',
        responseSchema: 'InboundOption',
        responseSchemaArray: true,
      },
      {
        method: 'GET',
        path: '/panel/api/inbounds/get/:id',
        summary: 'Fetch a single inbound by numeric ID.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/add',
        summary: 'Create a new inbound. Send the full inbound payload (protocol, port, settings, streamSettings, sniffing, remark, expiryTime, total, enable). settings, streamSettings, and sniffing may be sent as nested JSON objects (preferred) or as JSON-encoded strings (legacy).',
        body:
          '{\n  "enable": true,\n  "remark": "VLESS-443",\n  "listen": "",\n  "port": 443,\n  "protocol": "vless",\n  "expiryTime": 0,\n  "total": 0,\n  "settings": {\n    "clients": [{ "id": "...", "email": "user1" }],\n    "decryption": "none",\n    "fallbacks": []\n  },\n  "streamSettings": {\n    "network": "tcp",\n    "security": "reality",\n    "realitySettings": { "show": false, "dest": "..." }\n  },\n  "sniffing": {\n    "enabled": true,\n    "destOverride": ["http", "tls"]\n  }\n}',
        errorResponse:
          '{\n  "success": false,\n  "msg": "Port 443 is already in use"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/del/:id',
        summary: 'Delete an inbound by ID. Also removes its associated client stats rows.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/bulkDel',
        summary: 'Delete many inbounds in one call. Processes the list sequentially; failures are reported per id and the rest still proceed. Restarts xray at most once.',
        body: '{\n  "ids": [1, 2, 3]\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "deleted": 2,\n    "skipped": [\n      { "id": 3, "reason": "..." }\n    ]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/update/:id',
        summary: 'Replace an inbound’s configuration. Body shape mirrors /add. Heavy on inbounds with thousands of clients — prefer /setEnable for enable-only flips.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/setEnable/:id',
        summary: 'Toggle only the enable flag without serialising the whole settings JSON. Recommended for UI switches on large inbounds.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
        body: '{\n  "enable": false\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/:id/resetTraffic',
        summary: 'Zero out upload + download counters for a single inbound. Does not touch per-client counters.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/:id/delAllClients',
        summary: 'Remove every client attached to a single inbound while keeping the inbound itself. Collects emails from settings.clients[] and feeds them into the optimized bulk-delete path (runtime user removal + traffic-row cleanup + SyncInbound). Destructive and cannot be undone.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Inbound ID.' },
        ],
        response: '{\n  "success": true,\n  "obj": {\n    "deleted": 12\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/resetAllTraffics',
        summary: 'Reset upload + download counters on every inbound. Destructive — accounting history is lost.',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/import',
        summary: 'Bulk-import an inbound from a JSON blob (e.g. one exported via the UI). The body uses form encoding with a single "data" field.',
        params: [
          { name: 'data', in: 'body (form)', type: 'string', desc: 'JSON-encoded inbound payload.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/verifiedNodeSnapshot',
        summary: 'Experimental signed node snapshot for a separately provisioned bearer-token sender stream. Fails closed on incomplete local data; does not poll the runtime or prove historical completeness.',
        params: [{ name: 'challenge', in: 'body (json)', type: 'string', desc: 'Base64 unpredictable 32-byte challenge, echoed in the signed snapshot.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/trafficReadiness',
        summary: 'Experimental authenticated readiness challenge for an already registered global snapshot receiver. Does not activate a sender or attest reconciliation.',
        params: [
          { name: 'version', in: 'body (json)', type: 'integer', desc: 'Protocol version, currently 1.' },
          { name: 'sender', in: 'body (json)', type: 'string', desc: 'Registered sender identity.' },
          { name: 'generation', in: 'body (json)', type: 'string', desc: 'Registered generation.' },
          { name: 'nonce', in: 'body (json)', type: 'string', desc: 'Base64 unpredictable 32-byte challenge.' },
          { name: 'mac', in: 'body (json)', type: 'string', desc: 'Base64 token-derived challenge HMAC.' },
        ],
        response: '{\n  "success": true,\n  "obj": { "challenge": {}, "lastSequence": 0, "mac": "base64" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/pushVerifiedClientTraffics',
        summary: 'Experimental ordered global snapshot receiver. Requires a bearer token bound to a pre-provisioned sender and generation; the current legacy endpoint is not protected by this route.',
        params: [
          { name: 'version', in: 'body (json)', type: 'integer', desc: 'Envelope protocol version, currently 1.' },
          { name: 'sender', in: 'body (json)', type: 'string', desc: 'Registered sender identity.' },
          { name: 'generation', in: 'body (json)', type: 'string', desc: 'Registered sender generation.' },
          { name: 'sequence', in: 'body (json)', type: 'integer', desc: 'Durably reserved, strictly increasing sequence.' },
          { name: 'snapshot', in: 'body (json)', type: 'string', desc: 'Base64 of the exact JSON traffic array bytes.' },
          { name: 'mac', in: 'body (json)', type: 'string', desc: 'Base64 HMAC of the envelope using the token-derived key.' },
        ],
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/pushClientTraffics',
        summary: 'Receive a master panel\'s aggregated per-client usage, keyed by the master\'s GUID. Stored in a side table used only for the UI display overlay and local quota enforcement — never folded into the local counters that masters poll, so delta accounting stays intact. Called panel-to-panel by the node traffic sync job.',
        params: [
          { name: 'masterGuid', in: 'body (json)', type: 'string', desc: 'Stable GUID of the pushing master panel.' },
          { name: 'traffics', in: 'body (json)', type: 'object[]', desc: 'Client traffic rows; only email/up/down are read.' },
        ],
        body: '{\n  "masterGuid": "9f6c2d-…",\n  "traffics": [\n    { "email": "alice", "up": 1048576, "down": 2097152 }\n  ]\n}',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/inbounds/:id/fallbacks',
        summary: 'List the fallback rules attached to a master VLESS/Trojan TCP-TLS inbound. Each rule links one child inbound (the dest) to optional SNI/ALPN/path/dest/xver match criteria. When dest is empty the child inbound\'s listen+port is used.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Master inbound ID.' },
        ],
        response:
          '{\n  "success": true,\n  "obj": [\n    {\n      "id": 1,\n      "masterId": 10,\n      "childId": 11,\n      "name": "",\n      "alpn": "",\n      "path": "/vlws",\n      "dest": "",\n      "xver": 2,\n      "sortOrder": 0\n    }\n  ]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/inbounds/:id/fallbacks',
        summary: 'Replace the entire fallback list for a master inbound. Body is JSON. Triggers an Xray restart.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Master inbound ID.' },
          { name: 'fallbacks', in: 'body (json)', type: 'object[]', desc: 'Array of {childId, name, alpn, path, dest, xver, sortOrder} entries. Leave dest empty to auto-resolve from the child inbound\'s listen+port; set it (e.g. "8443", "127.0.0.1:8443", "/dev/shm/x.sock") to override.' },
        ],
        body: '{\n  "fallbacks": [\n    { "childId": 11, "path": "/vlws", "xver": 2 },\n    { "childId": 12, "alpn": "h2", "dest": "8443" }\n  ]\n}',
        response: '{\n  "success": true,\n  "msg": "Inbound updated"\n}',
      },
    ],
  },

  {
    id: 'server',
    title: 'Server',
    description:
      'System status, log retrieval, certificate generators, Xray binary management, and backup/restore. All under /panel/api/server.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/server/status',
        summary: 'Real-time machine snapshot: CPU, memory, swap, disk, network IO, load averages, open connections, Xray state. Cached and refreshed every 2 seconds in the background.',
        response: '{\n  "success": true,\n  "obj": {\n    "cpu": 12.5,\n    "mem": { "current": 2147483648, "total": 8589934592 },\n    "swap": { "current": 0, "total": 4294967296 },\n    "disk": { "current": 53687091200, "total": 268435456000 },\n    "netIO": { "up": 1073741824, "down": 2147483648 },\n    "xray": { "state": "running", "version": "v26.9.9" },\n    "tcpCount": 42,\n    "load": { "load1": 0.5, "load5": 0.3, "load15": 0.2 }\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/isp-stats',
        summary: 'Get privacy-preserving aggregated per-ISP/ASN latency, error rate, threshold alerts, and active ISP Health settings (no individual IPs or PII).',
        response: '{\n  "success": true,\n  "obj": { "buckets": [], "alerts": [], "config": { "enabled": true, "minSamples": 5, "maxErrorRatePct": 20, "maxAvgLatencyMs": 800, "alertCooldownMin": 30, "notifyEnabled": false } }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/isp-config',
        summary: 'Persist ISP Health sampling and alert threshold settings into the panel settings store.',
        body: '{\n  "enabled": true,\n  "minSamples": 5,\n  "maxErrorRatePct": 20,\n  "maxAvgLatencyMs": 800,\n  "alertCooldownMin": 30,\n  "notifyEnabled": false\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/isp-stats/reset',
        summary: 'Clear in-memory ISP Health buckets and alert cooldown state.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/optimizer/status',
        summary: 'Read the Linux VPS Optimizer capability snapshot: MemAvailable and optional memory PSI pressure, panel database-pool occupancy, swap use, vm.swappiness, PHOENIX-managed swap state, supported package manager, and which fixed actions are available. No host change occurs.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/optimizer/actions',
        summary: 'Run exactly one allowlisted VPS Optimizer action. Ordinary host-changing actions first capture a local latest recovery point; release_panel_memory is ephemeral and only asks the current Go panel runtime to return unused heap pages, without restarting or directly managing Xray or any other process. PHOENIX-managed swap creation and sysctl state can be restored with rollback_latest, while managed-swap removal permanently deletes the PHOENIX-owned file to reclaim its disk space and cannot be automatically restored. Package/cache/trim operations retain a record but need a provider or VM snapshot for true rollback. Requires a recently reauthenticated interactive superadmin browser session; Bearer tokens are refused. An otherwise valid session whose recent-authentication proof expired receives HTTP 428 so the panel can request password confirmation without navigating away. The action accepts no shell command, package name, URL, repository, script, path, or custom arguments. Linux vm.swappiness is a reclaim preference and cannot guarantee a 50% RAM trigger or 50/50 RAM/swap use. Successful swappiness updates are read back from the kernel and PHOENIX persistence file before being reported as verified.',
        params: [
          { name: 'action', in: 'body (json)', type: 'string', desc: 'One of update_system, install_operational_tools, clean_package_cache, trim_filesystems, set_swappiness, create_managed_swap, remove_managed_swap, release_panel_memory, or rollback_latest. Host-changing actions create a latest local recovery point first. release_panel_memory is ephemeral and affects only unused Go heap pages held by this panel process. remove_managed_swap is deliberately destructive: it permanently deletes only PHOENIX’s managed swap file and cannot be automatically rolled back.' },
          { name: 'swappiness', in: 'body (json)', type: 'integer', optional: true, desc: 'Required only for set_swappiness. Integer 1 through 100.' },
          { name: 'swapSizeGiB', in: 'body (json)', type: 'integer', optional: true, desc: 'Required only for create_managed_swap. One of 1, 2, 4, or 8.' },
        ],
        body: '{\n  "action": "set_swappiness",\n  "swappiness": 50\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/cpuHistory/:bucket',
        summary: 'Legacy: aggregated CPU history. Use /history/cpu/:bucket instead — same data with a uniform {t, v} shape.',
        params: [
          { name: 'bucket', in: 'path', type: 'number', desc: 'Bucket size in seconds. Allowed: 2, 30, 60, 120, 180, 300.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/server/history/:metric/:bucket',
        summary: 'Aggregated time-series for one metric. Returns an array of {t, v} samples covering the last ~6 hours.',
        params: [
          { name: 'metric', in: 'path', type: 'string', desc: 'cpu | mem | netUp | netDown | online | load1 | load5 | load15.' },
          { name: 'bucket', in: 'path', type: 'number', desc: 'Bucket size in seconds. Allowed: 2, 30, 60, 120, 180, 300.' },
        ],
        response: '{\n  "success": true,\n  "obj": [\n    { "t": 1700000000, "v": 12.5 },\n    { "t": 1700000002, "v": 13.1 }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/xrayMetricsState',
        summary: 'Xray runtime metrics state — whether the xray config has a `metrics` block, which expvar keys are flowing, and the current snapshot values for each. Returns an empty state when metrics are not configured.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/xrayMetricsHistory/:metric/:bucket',
        summary: 'Time-series history for one Xray runtime metric over the last ~6 hours. Same {t, v} shape as /history/:metric/:bucket.',
        params: [
          { name: 'metric', in: 'path', type: 'string', desc: 'xrAlloc | xrSys | xrHeapObjects | xrNumGC | xrPauseNs.' },
          { name: 'bucket', in: 'path', type: 'number', desc: 'Bucket size in seconds. Allowed: 2, 30, 60, 120, 180, 300.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/server/xrayObservatory',
        summary: 'Latest snapshot from the Xray observatory — per-outbound latency, health status, and last-probe time. Only populated when the Xray config has an observatory configured.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/xrayObservatoryHistory/:tag/:bucket',
        summary: 'Time-series of observatory probe results for one outbound tag. Same {t, v} shape as the other history endpoints.',
        params: [
          { name: 'tag', in: 'path', type: 'string', desc: 'Outbound tag from the observatory config.' },
          { name: 'bucket', in: 'path', type: 'number', desc: 'Bucket size in seconds. Allowed: 2, 30, 60, 120, 180, 300.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/server/getXrayVersion',
        summary: 'Check GitHub for the highest compatible Xray-core release available for this host.',
        response: '{\n  "success": true,\n  "obj": ["v26.9.9"]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getPanelUpdateInfo',
        summary: 'Check whether a newer PHOENIX release is available on GitHub. Pass ?force=true to bypass the short-lived server-side cache.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getConfigJson',
        summary: 'Return the assembled Xray config that\u2019s currently running on this host.',
        response: '{\n  "success": true,\n  "obj": {\n    "log": { "loglevel": "warning" },\n    "inbounds": [...],\n    "outbounds": [...],\n    "routing": { "rules": [...] }\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getDb',
        summary: 'Stream the database backup as an attachment. Requires an interactive superadmin browser session; Bearer tokens are refused.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getMigration',
        summary: 'Stream a cross-engine migration file as an attachment: a .dump (SQL text) on SQLite, or a .db SQLite database built from live PostgreSQL data. Requires an interactive superadmin browser session; Bearer tokens are refused.',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getNewUUID',
        summary: 'Generate a fresh UUID v4. Convenience helper for client IDs.',
        response: '{\n  "success": true,\n  "obj": "550e8400-e29b-41d4-a716-446655440000"\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getWebCertFiles',
        summary: 'Return this panel\'s own web TLS certificate and key file paths. The central panel calls it on a node (via the node API token) so "Set Cert from Panel" fills a node-assigned inbound with paths that exist on the node.',
        response: '{\n  "success": true,\n  "obj": {\n    "webCertFile": "/root/cert/example.com/fullchain.pem",\n    "webKeyFile": "/root/cert/example.com/privkey.pem"\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/descendants',
        summary: 'Read-only summaries (guid, parentGuid, name, address, status, versions) of the nodes this panel manages. A parent panel calls it on a node (via the node API token) to surface transitive sub-nodes in a chained topology. Counts are computed by the parent, not returned here.',
        response: '{\n  "success": true,\n  "obj": [\n    {\n      "guid": "c3d4-...",\n      "parentGuid": "a1b2-...",\n      "name": "Node3",\n      "address": "10.0.0.3",\n      "status": "online"\n    }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getNewX25519Cert',
        summary: 'Generate a new X25519 keypair for Reality.',
        response: '{\n  "success": true,\n  "obj": {\n    "privateKey": "uN9qLfV3zH8w...",\n    "publicKey": "5v8xPqR2sM7k..."\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getNewmldsa65',
        summary: 'Generate a new ML-DSA-65 keypair (post-quantum signature). Returns {privateKey, publicKey, seed}.',
        response: '{\n  "success": true,\n  "obj": {\n    "privateKey": "mdsa65priv...",\n    "publicKey": "mdsa65pub...",\n    "seed": "random-seed..."\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getNewmlkem768',
        summary: 'Generate a new ML-KEM-768 keypair (post-quantum KEM). Returns {clientKey, serverKey}.',
        response: '{\n  "success": true,\n  "obj": {\n    "clientKey": "mlkem768-client...",\n    "serverKey": "mlkem768-server..."\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/getNewVlessEnc',
        summary: 'Generate VLESS encryption auth options. Returns an auths array each with id, label, encryption, and decryption fields.',
        response: '{\n  "success": true,\n  "obj": {\n    "auths": [\n      { "id": 0, "label": "Auth #0", "encryption": "aes-256-gcm", "decryption": "" }\n    ]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/stopXrayService',
        summary: 'Stop the Xray binary. All proxies go offline immediately.',
        errorResponse:
          '{\n  "success": false,\n  "msg": "Xray is not running"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/restartXrayService',
        summary: 'Reload Xray with the current config. Typically required after structural inbound or routing changes.',
        errorResponse:
          '{\n  "success": false,\n  "msg": "Xray config is invalid: ..."\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/stopOpenVPNService',
        summary: 'Stop all managed OpenVPN daemons and hold reconciliation until the service is started again. Returns after the manager has stopped the processes.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/startOpenVPNService',
        summary: 'Resume the managed OpenVPN service and reconcile enabled OpenVPN inbounds immediately.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/restartOpenVPNService',
        summary: 'Stop and start the managed OpenVPN daemons using the current inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/updateOpenVPNService',
        summary: 'Resume OpenVPN reconciliation and apply the current OpenVPN inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/stopL2TPService',
        summary: 'Stop the managed L2TP/IPsec daemon group and hold reconciliation until the service is started again.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/startL2TPService',
        summary: 'Resume the managed L2TP/IPsec service and reconcile the enabled L2TP inbound immediately.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/restartL2TPService',
        summary: 'Stop and start the managed L2TP/IPsec daemon group using the current inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/updateL2TPService',
        summary: 'Resume L2TP/IPsec reconciliation and apply the current inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/stopPPPVPNService',
        summary: 'Stop all managed SSTP/PPTP daemons and hold reconciliation until the service is started again.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/startPPPVPNService',
        summary: 'Resume managed SSTP/PPTP reconciliation and reconcile enabled inbounds immediately.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/restartPPPVPNService',
        summary: 'Stop and start the managed SSTP/PPTP daemons using the current inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/updatePPPVPNService',
        summary: 'Resume SSTP/PPTP reconciliation and apply the current inbound configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/installXray/:version',
        summary: 'Download, verify, and install the latest compatible Xray-core release; failed updates roll back automatically.',
        params: [
          { name: 'version', in: 'path', type: 'string', desc: 'Version tag returned by getXrayVersion; the server accepts only the current compatible release.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/server/updatePanel',
        summary: 'Self-update the panel to the latest version. The server restarts on success.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/updateGeofile',
        summary: 'Refresh the default GeoIP / GeoSite data files. Body can include a fileName, or use the /:fileName variant.',
        params: [
          { name: 'fileName', in: 'body (form)', type: 'string', desc: 'Filename to update (e.g. geoip.dat, geosite.dat). Omit to update all defaults.' },
        ],
        body: 'fileName=geoip.dat',
      },
      {
        method: 'POST',
        path: '/panel/api/server/updateGeofile/:fileName',
        summary: 'Refresh a single Geo file by filename (e.g. geoip.dat, geosite.dat).',
        params: [
          { name: 'fileName', in: 'path', type: 'string', desc: 'Filename of the data file to refresh.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/server/logs/:count',
        summary: 'Return the last N lines of the panel\u2019s own log.',
        params: [
          { name: 'count', in: 'path', type: 'number', desc: 'Number of trailing log lines.' },
        ],
        body: '{\n  "level": "info",\n  "syslog": false\n}',
        response: '{\n  "success": true,\n  "obj": "2025/01/01 12:00:00 [INFO] Server started\\n2025/01/01 12:00:01 [INFO] Xray is running"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/xraylogs/:count',
        summary: 'Return the last N lines of the Xray process log.',
        params: [
          { name: 'count', in: 'path', type: 'number', desc: 'Number of trailing log lines.' },
          { name: 'filter', in: 'body (form)', type: 'string', desc: 'Keyword filter — only lines containing this string.' },
          { name: 'showDirect', in: 'body (form)', type: 'string', desc: '"true" to include direct (freedom) traffic lines.' },
          { name: 'showBlocked', in: 'body (form)', type: 'string', desc: '"true" to include blocked (blackhole) traffic lines.' },
          { name: 'showProxy', in: 'body (form)', type: 'string', desc: '"true" to include proxy traffic lines.' },
        ],
        body: 'filter=error&showDirect=false&showBlocked=true&showProxy=true',
        response: '{\n  "success": true,\n  "obj": "2025/01/01 12:00:00 rejected  vless  proxy  example.com  reason: no valid user\\n2025/01/01 12:00:01 direct  freedom  ok"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/server/amneziawglogs/:count',
        summary:
          'Return live AmneziaWG peer activity (handshake, endpoint, transfer) plus the panel’s own AmneziaWG event lines.',
        params: [
          {
            name: 'count',
            in: 'path',
            type: 'number',
            desc: 'Maximum peer rows and event lines to return.',
          },
          {
            name: 'filter',
            in: 'body (form)',
            type: 'string',
            desc: 'Keyword filter — only rows/lines containing this string.',
          },
        ],
        body: 'filter=awg1',
        responseSchema: 'AmneziaWGLogs',
      },
      {
        method: 'POST',
        path: '/panel/api/server/importDB',
        summary: 'Restore the panel DB from an uploaded SQLite file (multipart form, field name "db"). The panel restarts after restore. Destructive and restricted to an interactive superadmin browser session; Bearer tokens are refused.',
        params: [
          { name: 'db', in: 'body (multipart)', type: 'file', desc: 'SQLite database file to upload.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/server/getNewEchCert',
        summary: 'Generate a new ECH (Encrypted Client Hello) keypair and config list for the given SNI.',
        params: [
          { name: 'sni', in: 'body (form)', type: 'string', desc: 'Server Name Indication to generate the ECH config for.' },
        ],
        body: 'sni=example.com',
        response: '{\n  "success": true,\n  "obj": {\n    "echKeySet": "...",\n    "echServerKeys": [...],\n    "echConfigList": "..."\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/server/clientIps',
        summary: 'Fetch the fully aggregated inbound_client_ips database table. Used by nodes to sync recently active IPs across the cluster.',
        responseSchema: 'InboundClientIps',
        responseSchemaArray: true,
      },
      {
        method: 'POST',
        path: '/panel/api/server/clientIps',
        summary: 'Submit a list of recently active IP timestamps. The panel merges them with the existing database to maintain a unified global IP-limit view.',
        params: [
          { name: 'ips', in: 'body (json)', type: 'object[]', desc: 'Array of InboundClientIps to merge.' },
        ],
      },
    ],
  },

  {
    id: 'clients',
    title: 'Clients',
    description:
      'Manage clients as first-class entities that can be attached to one or more inbounds. A single client row drives the settings.clients entry in every inbound it belongs to. Endpoints live under /panel/api/clients.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/clients/list',
        summary: 'List every client with its attached inbound IDs and traffic record. The reverse field, if set, is returned as a nested JSON object (legacy JSON-encoded-string form is still accepted on write).',
        response:
          '{\n  "success": true,\n  "obj": [\n    {\n      "id": 1,\n      "email": "alice@example.com",\n      "subId": "abcd1234",\n      "uuid": "...",\n      "totalGB": 53687091200,\n      "expiryTime": 1735689600000,\n      "enable": true,\n      "reverse": null,\n      "inboundIds": [3, 5],\n      "traffic": { "up": 1024, "down": 4096, "enable": true }\n    }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/export',
        summary: 'Export a versioned client transfer envelope containing client credentials, multi-protocol fields, inbound attachments, flow overrides, and consumed traffic counters. Repeat email to export only an exact selected set; unknown, blank, or reseller-out-of-scope selections are rejected instead of being silently omitted. Without email, exports every authorized client. Database IDs and IP history are excluded.',
        params: [
          { name: 'email', in: 'query', type: 'string', optional: true, desc: 'Repeat for each client email to export, for example ?email=alice&email=bob. Omit for the full authorized scope; selected values are normalized case-insensitively and must all exist in the caller scope.' },
        ],
        response: '{\n  "format": "phoenix-client-transfer",\n  "version": 1,\n  "exportedAt": "2026-01-01T00:00:00Z",\n  "clients": []\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/checkout-link/:email',
        summary: 'Issue a signed, expiring public checkout link token for one client (resellers only for their own clients). Build the client URL as <basePath>/panel/checkout?ref=<token>.',
        params: [{ name: 'email', in: 'path', type: 'string', desc: 'Client email.' }],
        response: '{\n  "success": true,\n  "obj": { "token": "example-checkout-token" }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/list/paged',
        summary: 'Filter, sort, and paginate clients on the server. Each item is a slim row (no uuid/password/auth/flow/security/reverse/tgId) so the clients page can ship 25-ish rows in a few KB instead of the full table. The response also includes a summary computed across the full DB row set so dashboard counters stay stable as the user paginates or filters. Page size capped at 200; fetch /get/:email to obtain the full per-client payload for an edit/info modal.',
        params: [
          { name: 'page', in: 'query', type: 'number', desc: '1-indexed page number. Defaults to 1.' },
          { name: 'pageSize', in: 'query', type: 'number', desc: 'Rows per page. Defaults to 25, capped at 200.' },
          { name: 'search', in: 'query', type: 'string', desc: 'Case-insensitive substring match on email / subId / comment.' },
          { name: 'filter', in: 'query', type: 'string', desc: 'Status bucket: online | active | deactive | depleted | expiring.' },
          { name: 'protocol', in: 'query', type: 'string', desc: 'Match clients attached to at least one inbound of this protocol (vless, vmess, trojan, shadowsocks, ...).' },
          { name: 'reseller', in: 'query', type: 'string', optional: true, desc: 'Admin-only comma-separated reseller IDs. Matches only explicit reseller-client ownership mappings, never inbound assignment.' },
          { name: 'sort', in: 'query', type: 'string', desc: 'Sort key: enable | email | inboundIds | traffic | remaining | expiryTime.' },
          { name: 'order', in: 'query', type: 'string', desc: 'ascend or descend.' },
        ],
        response:
          '{\n  "success": true,\n  "obj": {\n    "items": [\n      {\n        "email": "alice@example.com",\n        "subId": "abcd1234",\n        "enable": true,\n        "totalGB": 53687091200,\n        "expiryTime": 1735689600000,\n        "limitIp": 0,\n        "reset": 0,\n        "inboundIds": [3, 5],\n        "traffic": { "up": 1024, "down": 4096, "enable": true },\n        "createdAt": 1735000000000,\n        "updatedAt": 1735100000000\n      }\n    ],\n    "total": 2000,\n    "filtered": 47,\n    "page": 1,\n    "pageSize": 25,\n    "summary": {\n      "total": 2000,\n      "active": 1850,\n      "online": ["alice@example.com"],\n      "depleted": [],\n      "expiring": [],\n      "deactive": []\n    }\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/get/:email',
        summary: 'Fetch one client by email, including the inbound IDs it is attached to.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
        ],
        response:
          '{\n  "success": true,\n  "obj": {\n    "client": { "id": 1, "email": "alice@example.com", ... },\n    "inboundIds": [3, 5]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/add',
        summary: 'Create a new client and attach it to one or more inbounds in a single call. Body is JSON. Per-protocol secrets (UUID for VLESS/VMess, password for Trojan/Shadowsocks, auth for Hysteria) are generated server-side when omitted, so callers can send only the universal fields.',
        params: [
          { name: 'client', in: 'body (json)', type: 'object', desc: 'Client fields: email, subId, id (uuid), password, auth, flow, totalGB, expiryTime, limitIp, tgId (numeric Telegram user ID, 0 = none), comment, enable.' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', desc: 'Inbound IDs to attach the client to. At least one required.' },
          { name: 'salePrice', in: 'body (json)', type: 'object', optional: true, desc: 'For reseller-created clients: optional self-declared {amountMinor, currency}; non-negative integer minor units and a supported currency code. Not payment verification.' },
        ],
        body: '{\n  "client": {\n    "email": "alice@example.com",\n    "totalGB": 53687091200,\n    "expiryTime": 1735689600000,\n    "tgId": 0,\n    "limitIp": 0,\n    "enable": true\n  },\n  "inboundIds": [3, 5]\n}',
        response: '{\n  "success": true,\n  "msg": "Client added"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/import',
        summary: 'Preflight and import a versioned client transfer envelope. The operation rejects duplicate or colliding credentials, invalid attachments, and out-of-scope reseller data before mutating clients; the response reports created, updated, failed, and restart counts.',
        body: '{\n  "format": "phoenix-client-transfer",\n  "version": 1,\n  "clients": []\n}',
        errorResponse: '{\n  "success": false,\n  "msg": "Client transfer validation failed"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/update/:email',
        summary: 'Update an existing client by email. Changes propagate to every attached inbound. Body is the JSON client payload — supply the full set of fields you want to keep (the server replaces the row, it does not patch).',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Current client email (unique identifier).' },
        ],
        body: '{\n  "email": "alice@example.com",\n  "totalGB": 107374182400,\n  "expiryTime": 1767225600000,\n  "tgId": 123456789,\n  "enable": true\n}',
        response: '{\n  "success": true,\n  "msg": "Client updated"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/del/:email',
        summary: 'Delete a client by email. Removes it from every attached inbound and drops its traffic record unless keepTraffic=1 is passed.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
          { name: 'keepTraffic', in: 'query', type: 'integer', desc: 'Pass 1 to retain the xray_client_traffic row after deletion.' },
        ],
        response: '{\n  "success": true,\n  "msg": "Client deleted"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/:email/attach',
        summary: 'Attach an existing client to one or more additional inbounds. Body is JSON.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', desc: 'Inbound IDs to attach.' },
        ],
        body: '{\n  "inboundIds": [7, 9]\n}',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/:email/detach',
        summary: 'Detach a client from one or more inbounds without deleting the client.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', desc: 'Inbound IDs to detach.' },
        ],
        body: '{\n  "inboundIds": [5]\n}',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/resetAllTraffics',
        summary: 'Admin only; reseller requests are temporarily rejected to protect usage accounting. Reset the up/down counters for every client globally. Quotas and expiry are not affected. Triggers an Xray restart if any counter actually moved.',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/delDepleted',
        summary: 'Delete every client whose traffic quota is exhausted (used >= total, when reset is disabled) or whose expiry has passed. Returns the deleted count and triggers an Xray restart when any client was on a running inbound.',
        response: '{\n  "success": true,\n  "obj": {\n    "deleted": 0\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkAdjust',
        summary: 'Shift expiry and/or traffic quota for many clients in one call. addDays/addBytes may be negative. Clients with unlimited expiry (expiryTime=0) or unlimited traffic (totalGB=0) are skipped for the corresponding field — bulk extend never converts unlimited to limited. Returns the adjusted count and per-email skip reasons.',
        body: '{\n  "emails": ["alice", "bob"],\n  "addDays": 30,\n  "addBytes": 53687091200\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "adjusted": 2,\n    "skipped": [\n      { "email": "carol", "reason": "unlimited expiry" }\n    ]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkDel',
        summary: 'Delete many clients in one call. The server processes the list sequentially so each delete sees the committed state of the previous one — avoids the race the per-email fan-out had on the panel side. Pass keepTraffic=true to retain the xray_client_traffic rows after deletion.',
        body: '{\n  "emails": ["alice", "bob"],\n  "keepTraffic": false\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "deleted": 2,\n    "skipped": [\n      { "email": "carol", "reason": "client not found" }\n    ]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkCreate',
        summary: 'Create many clients in one call. Body is a JSON array of {client, inboundIds} payloads — the same shape /add accepts. Items are processed sequentially; per-email skip reasons are returned for items that fail (e.g., duplicate email). Triggers a single Xray restart at the end if any inbound was running.',
        body: '[\n  {\n    "client": {\n      "email": "alice@example.com",\n      "totalGB": 53687091200,\n      "expiryTime": 0,\n      "enable": true\n    },\n    "inboundIds": [7]\n  },\n  {\n    "client": {\n      "email": "bob@example.com",\n      "totalGB": 53687091200,\n      "expiryTime": 0,\n      "enable": true\n    },\n    "inboundIds": [7, 9]\n  }\n]',
        response: '{\n  "success": true,\n  "obj": {\n    "created": 2,\n    "skipped": [\n      { "email": "alice@example.com", "reason": "email already in use" }\n    ]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/groups/bulkAdd',
        summary: 'Add many clients to a group in one call. Updates clients.group_name and patches the matching client entry inside every owning inbound\'s settings JSON in a single transaction. If the group name does not yet exist (in client_groups or as a derived label), it is auto-created as a persistent group. To clear the group label, use /groups/bulkRemove instead.',
        body: '{\n  "emails": ["alice", "bob"],\n  "group": "customer-a"\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "affected": 2\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/groups/bulkRemove',
        summary: 'Clear the group label on many clients in one call. Inverse of /groups/bulkAdd. Clients themselves are kept — only the group label is cleared from clients.group_name and from each owning inbound\'s settings JSON. Groups become empty if all their members are removed.',
        body: '{\n  "emails": ["alice", "bob"]\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "affected": 2\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkAttach',
        summary: 'Attach many existing clients to many inbounds in one call. Each client keeps its identity (email/UUID/password/subId) and a shared traffic row; all clients are added to a target inbound in a single AddInboundClient call. Clients already present on a target are reported under skipped. Returns per-email attached/skipped/errors lists and triggers a single Xray restart if any target inbound was running.',
        params: [
          { name: 'emails', in: 'body (json)', type: 'array', desc: 'Emails of existing clients to attach.' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', desc: 'Target inbound IDs to attach every client to.' },
        ],
        body: '{\n  "emails": ["alice", "bob"],\n  "inboundIds": [7, 9]\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "attached": ["alice", "bob"],\n    "skipped": ["bob"],\n    "errors": []\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkDetach',
        summary: 'Mirror of bulkAttach: detach many existing clients from many inbounds in one call. For each email, intersects the client\'s current inbounds with the requested set and detaches from those only; (email, inbound) pairs where the client is not currently attached are silently no-ops. Emails not attached to any of the requested inbounds are reported under skipped. Client records are kept even if they become orphaned — use bulkDel for full removal. Returns per-email detached/skipped/errors lists and triggers a single Xray restart if any target inbound was running.',
        params: [
          { name: 'emails', in: 'body (json)', type: 'array', desc: 'Emails of existing clients to detach.' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', desc: 'Inbound IDs to detach the clients from.' },
        ],
        body: '{\n  "emails": ["alice", "bob"],\n  "inboundIds": [7, 9]\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "detached": ["alice", "bob"],\n    "skipped": [],\n    "errors": []\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/bulkResetTraffic',
        summary: 'Admin only; reseller requests are temporarily rejected to protect usage accounting. Zero up/down counters for many clients in one call. Loops the single-reset path so each client is re-enabled across its attached inbounds and pushed to Xray/remote nodes. Returns the count of successfully reset clients.',
        body: '{\n  "emails": ["alice", "bob"]\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "affected": 2\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/groups',
        summary: 'List all client groups with their member counts. Merges persisted groups (rows in client_groups, including empty placeholders) with the distinct group_name values currently set on clients. Sorted alphabetically (case-insensitive).',
        response: '{\n  "success": true,\n  "obj": [\n    { "name": "customer-a", "clientCount": 5 },\n    { "name": "internal", "clientCount": 0 }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/groups/:name/emails',
        summary: 'Return just the email list of clients that currently belong to the given group. Useful for fanning a single bulk action over an entire group without round-tripping the full client list.',
        params: [
          { name: 'name', in: 'path', type: 'string', desc: 'Group name (URL-encoded).' },
        ],
        response: '{\n  "success": true,\n  "obj": ["alice", "bob", "carol"]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/groups/create',
        summary: 'Create a new empty (placeholder) group. The group becomes selectable in client forms and the filter drawer even before any client is added to it. Errors if a group with the same name already exists.',
        body: '{\n  "name": "customer-a"\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "name": "customer-a"\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/groups/rename',
        summary: 'Rename a group. The new name is applied to the client_groups row AND propagated to every matching client (both clients.group_name and the client entry inside every owning inbound\'s settings JSON) in a single transaction. Returns the number of clients whose label was updated.',
        body: '{\n  "oldName": "customer-a",\n  "newName": "tier-1"\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "affected": 5\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/groups/delete',
        summary: 'Remove a group. Deletes the client_groups row and clears the group label from every matching client (both clients.group_name and the inbound settings JSON). The clients themselves are NOT deleted — use /bulkDel after filtering by group for that. Returns the count of clients whose label was cleared.',
        body: '{\n  "name": "customer-a"\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "affected": 5\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/resetTraffic/:email',
        summary: 'Admin only; reseller requests are temporarily rejected to protect usage accounting. Zero out a single client’s up/down counters. Re-enables the client across every attached inbound and pushes the change to Xray (or the remote node) so depleted users can connect again immediately.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/clients/updateTraffic/:email',
        summary: 'Admin only; reseller requests are temporarily rejected to protect usage accounting. Manually adjust a client’s upload + download counters. Useful for migrations from external accounting systems.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        body: '{\n  "upload": 1073741824,\n  "download": 5368709120\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/ips/:email',
        summary: 'List source IPs that have connected with the given client’s credentials. Returns an array of "ip (timestamp)" strings.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/clients/clearIps/:email',
        summary: 'Reset the recorded IP list for a client.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/clients/devices/:email',
        summary: 'List HWID-registered devices for a client (device limit feature). Each entry carries hwid, ip, userAgent, createdAt and lastSeenAt. Only clients with a device limit register devices.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        response: '{\n  "success": true,\n  "obj": [\n    {\n      "email": "user1",\n      "hwid": "d4f1...",\n      "ip": "203.0.113.7",\n      "userAgent": "v2rayNG/1.9.16",\n      "createdAt": 1700000000000,\n      "lastSeenAt": 1700000500000\n    }\n  ]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/devices/:email/del',
        summary: 'Unregister one device (HWID) of a client, freeing a device slot so the user can register another device.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        body: '{\n  "hwid": "d4f1..."\n}',
        response: '{\n  "success": true,\n  "obj": { "removed": true }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/devices/:email/ban',
        summary: 'Ban one device (HWID) of a client so it cannot fetch subscriptions, even if the client has no device limit.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        body: '{\n  "hwid": "d4f1...",\n  "reason": "shared subscription"\n}',
        response: '{\n  "success": true,\n  "obj": { "banned": true }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/devices/:email/unban',
        summary: 'Remove the ban on one device (HWID) of a client.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        body: '{\n  "hwid": "d4f1..."\n}',
        response: '{\n  "success": true,\n  "obj": { "unbanned": true }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/devices/:email/reset',
        summary: 'Clear all HWID-registered devices for a client.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email.' },
        ],
        response: '{\n  "success": true,\n  "obj": { "removed": 2 }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/onlines',
        summary: 'List the emails of currently connected clients (last seen within the heartbeat window), deduped across every node.',
        response: '{\n  "success": true,\n  "obj": ["user1", "user2"]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/onlinesByGuid',
        summary: 'Online client emails grouped by the panelGuid of the node that physically hosts each client. The local panel uses its own GUID; each node (at any depth in a chain) uses its GUID. Lets the inbounds page attribute online status to the real node instead of the intermediate one it syncs through.',
        response: '{\n  "success": true,\n  "obj": {\n    "a1b2-...": ["user1"],\n    "c3d4-...": ["user1", "user2"]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/unattributedOnlinesByGuid',
        summary: 'Connection-API-confirmed online client emails grouped by the hosting panelGuid when Xray cannot identify the inbound tag. The inbounds UI uses this optional subset to avoid hiding an idle connected client because another inbound carried the latest byte delta.',
        response: '{\n  "success": true,\n  "obj": {\n    "a1b2-...": ["idle-user"]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/activeInbounds',
        summary: 'Inbound tags that carried traffic within the heartbeat window, grouped by the hosting node\'s panelGuid. Pairs with onlinesByGuid so the inbounds page only marks a multi-inbound client online on the inbounds it actually used. Nodes that do not report per-inbound activity are absent.',
        response: '{\n  "success": true,\n  "obj": {\n    "a1b2-...": ["in-443-tcp", "in-8443-tcp"]\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/lastOnline',
        summary: 'Map of client email → last-seen unix timestamp.',
        response: '{\n  "success": true,\n  "obj": {\n    "user1": 1700000000,\n    "user2": 1699999000\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/traffic/:email',
        summary: 'Traffic counters for a client identified by email.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique across the panel).' },
        ],
        responseSchema: 'ClientTraffic',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/subLinks/:subId',
        summary:
          'Return every protocol URL (vless://, vmess://, trojan://, ss://, hysteria://, hy2://) for clients matching the subscription ID. Same result set as /sub/<subId>, but as a JSON array — no base64. When an inbound has streamSettings.externalProxy set, one URL is emitted per external proxy. Empty array when the subId has no enabled clients.',
        params: [
          { name: 'subId', in: 'path', type: 'string', desc: "Subscription ID, taken from the client's subId field." },
        ],
        response:
          '{\n  "success": true,\n  "obj": [\n    "vless://uuid@host:443?security=reality&...#user1",\n    "vmess://eyJ2IjoyLC..."\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/links/:email',
        summary:
          "Return every URL for one client across all attached inbounds — the same strings the Copy URL button copies in the panel UI. Supported protocols: vmess, vless, trojan, shadowsocks, hysteria. If streamSettings.externalProxy is set, returns one URL per external proxy. Protocols without a URL form (socks, http, mixed, wireguard, dokodemo, tunnel) contribute nothing.",
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
        ],
        response:
          '{\n  "success": true,\n  "obj": [\n    "vless://uuid@host:443?...#user1"\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/clients/openvpn/:email',
        summary:
          'Return the ready-to-import .ovpn profile for a client\'s openvpn inbound: client/dev/proto/remote plus the embedded CA, server certificate and the client\'s own keypair (CN = client email). Resellers may only fetch profiles of their own clients. Fails when the client has no enabled local openvpn inbound or the daemon has not provisioned the certificates yet.',
        params: [
          { name: 'email', in: 'path', type: 'string', desc: 'Client email (unique identifier).' },
        ],
        response:
          '{\n  "success": true,\n  "obj": {\n    "inboundId": 7,\n    "inboundTag": "openvpn1",\n    "profile": "client\\ndev tun\\nproto udp\\nremote vpn.example.com 1194\\n...\\n<ca>\\n-----BEGIN CERTIFICATE-----\\n...\\n</ca>\\n<cert>\\n...\\n</cert>\\n<key>\\n...\\n</key>"\n  }\n}',
      },
    ],
  },

  {
    id: 'nodes',
    title: 'Nodes',
    description:
      'Manage remote PHOENIX panels acting as nodes for a central panel. All endpoints under /panel/api/nodes.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/nodes/list',
        summary: 'List every configured node with its connection details, health, and last heartbeat patch.',
        responseSchema: 'Node',
        responseSchemaArray: true,
      },
      {
        method: 'GET',
        path: '/panel/api/nodes/get/:id',
        summary: 'Fetch a single node by ID.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/nodes/webCert/:id',
        summary: 'Fetch a node\'s own web TLS certificate/key file paths (proxied to the node). Used by the inbound form\'s "Set Cert from Panel" so a node-assigned inbound gets paths that exist on the node, not the central panel.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
        response: '{\n  "success": true,\n  "obj": {\n    "webCertFile": "/root/cert/example.com/fullchain.pem",\n    "webKeyFile": "/root/cert/example.com/privkey.pem"\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/nodeSnapshot/producer',
        summary: 'Stage a token-bound node snapshot producer. Interactive superadmin only; requires reconciliation confirmation and never resets existing state.',
        params: [
          { name: 'tokenId', in: 'body (json)', type: 'integer', desc: 'Full-scope API token ID on this node.' },
          { name: 'reconciled', in: 'body (json)', type: 'boolean', desc: 'Confirm manual accounting and migration review.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/nodes/nodeSnapshot/producer/:tokenId',
        summary: 'Read the existing node snapshot producer identity and generation without revealing a token. Interactive superadmin only.',
        params: [{ name: 'tokenId', in: 'path', type: 'integer', desc: 'Producer API token ID.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/nodeSnapshot/receiver/:id',
        summary: 'Probe a fresh nonce-bound signed snapshot, then register a node receiver and disable legacy sync. Interactive superadmin only; failures do not fall back. Does not lift quota blocks.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Local node ID.' },
          { name: 'sender', in: 'body (json)', type: 'string', desc: 'Producer GUID transferred securely.' },
          { name: 'generation', in: 'body (json)', type: 'string', desc: 'Producer generation transferred securely.' },
          { name: 'reconciled', in: 'body (json)', type: 'boolean', desc: 'Confirm manual accounting and migration review.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/nodes/trafficSnapshot/sender/:id',
        summary: 'Read a provisioned sender identity, generation and last reserved sequence. Interactive superadmin session only; no token secret is returned.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Local node ID.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/trafficSnapshot/sender/:id',
        summary: 'Experimental: register a new verified snapshot sender for a node. Interactive superadmin session only; reconciled must be true. This stages the identity without enabling verified mode; it never resets an existing sequence.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Local node ID; must use HTTPS with standard TLS verification.' },
          { name: 'reconciled', in: 'body (json)', type: 'boolean', desc: 'Confirm manual accounting and rollout review.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/trafficSnapshot/sender/:id/activate',
        summary: 'Activate a staged sender after a fresh authenticated receiver readiness check. Interactive superadmin only; readiness does not establish accounting completeness or secure incoming snapshots.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Local node ID.' },
          { name: 'reconciled', in: 'body (json)', type: 'boolean', desc: 'Confirm manual accounting and rollout review.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/trafficSnapshot/receiver',
        summary: 'Experimental: register a verified snapshot receiver, binding an existing API token to the sender and generation. Interactive superadmin session only; existing streams cannot be replaced or reset.',
        params: [
          { name: 'tokenId', in: 'body (json)', type: 'integer', desc: 'Existing enabled, unexpired full-scope API token ID.' },
          { name: 'sender', in: 'body (json)', type: 'string', desc: 'Reconciled sender panel GUID.' },
          { name: 'generation', in: 'body (json)', type: 'string', desc: 'Generation supplied by the sender over a secure channel.' },
          { name: 'reconciled', in: 'body (json)', type: 'boolean', desc: 'Confirm manual accounting and rollout review.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/add',
        summary: 'Register a new remote node. Provide its URL, apiToken, and optional remark / allowPrivateAddress flag.',
        body:
          '{\n  "name": "de-fra-1",\n  "remark": "",\n  "scheme": "https",\n  "address": "node1.example.com",\n  "port": 2053,\n  "basePath": "/",\n  "apiToken": "abcdef...",\n  "enable": true,\n  "allowPrivateAddress": false\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/update/:id',
        summary: 'Replace a node\u2019s connection details. Same body shape as /add.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
        body: '{\n  "name": "de-fra-1",\n  "remark": "",\n  "scheme": "https",\n  "address": "node1.example.com",\n  "port": 2053,\n  "basePath": "/",\n  "apiToken": "abcdef...",\n  "enable": true,\n  "allowPrivateAddress": false\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/del/:id',
        summary: 'Delete a node. Inbounds bound to it are not auto-migrated.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/setEnable/:id',
        summary: 'Pause or resume traffic sync with this node.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
        body: '{\n  "enable": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/test',
        summary: 'Probe a node without saving it. Uses the body as connection details and returns the same heartbeat snapshot a registered node would have.',
        body: '{\n  "scheme": "https",\n  "address": "node1.example.com",\n  "port": 2053,\n  "basePath": "/",\n  "apiToken": "abcdef..."\n}',
        responseSchema: 'ProbeResultUI',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/certFingerprint',
        summary: "Connect to the node over HTTPS without verifying its certificate and return the leaf certificate's SHA-256 (base64). Used by the Add/Edit Node dialog to fetch and pin a self-signed certificate. Uses the same body as /test.",
        body: '{\n  "scheme": "https",\n  "address": "node1.example.com",\n  "port": 2053,\n  "basePath": "/"\n}',
        response: '{\n  "success": true,\n  "obj": "k3b1...base64-sha256...="\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/inbounds',
        summary: 'Use unsaved node connection details to list the remote inbounds available for selective import.',
        body: '{\n  "name": "de-fra-1",\n  "scheme": "https",\n  "address": "node1.example.com",\n  "port": 2053,\n  "basePath": "/",\n  "apiToken": "abcdef..."\n}',
        response: '{\n  "success": true,\n  "obj": [\n    { "tag": "inbound-443", "remark": "VLESS", "protocol": "vless", "port": 443 }\n  ]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/probe/:id',
        summary: 'Probe an existing node, updating its cached health state.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/nodes/updatePanel',
        summary: 'Trigger the official panel self-updater on each given node (downloads the latest release and restarts). Only enabled, online nodes are updated; offline/disabled ones are reported as skipped. Returns a per-node result list.',
        body: '{\n  "ids": [1, 2, 3]\n}',
        response: '{\n  "success": true,\n  "obj": [\n    { "id": 1, "name": "de-1", "ok": true },\n    { "id": 2, "name": "fr-1", "ok": false, "error": "node is offline" }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/nodes/history/:id/:metric/:bucket',
        summary: 'Aggregated metric history for a node — same shape as /server/history, scoped to one node.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Node ID.' },
          { name: 'metric', in: 'path', type: 'string', desc: 'cpu | mem.' },
          { name: 'bucket', in: 'path', type: 'number', desc: 'Bucket size in seconds. Allowed: 2, 30, 60, 120, 180, 300.' },
        ],
      },
    ],
  },

  {
    id: 'backup',
    title: 'Backup',
    description: 'Operations that interact with the configured Telegram bot.',
    endpoints: [
      {
        method: 'POST',
        path: '/panel/api/backuptotgbot',
        summary: 'Send a fresh DB backup to every Telegram chat configured as an admin recipient. No body, no params. Requires an interactive superadmin browser session; Bearer tokens are refused.',
      },
    ],
  },

  {
    id: 'settings',
    title: 'Settings',
    description:
      'Panel configuration and user credentials. Standard endpoints accept a logged-in session or Bearer token. API-token management, panel-admin management, certificate issuance, cloud-backup execution, and audit-log erasure require an interactive superadmin browser session and refuse Bearer tokens.',
    endpoints: [
      {
        method: 'POST',
        path: '/panel/api/setting/all',
        summary: 'Return every panel setting: web server, Telegram bot, subscription, security, LDAP. The full JSON blob that the Settings page edits.',
        response: '{\n  "success": true,\n  "obj": {\n    "webPort": 2053,\n    "webCertFile": "",\n    "webKeyFile": "",\n    "webBasePath": "/",\n    "subPort": 10882,\n    "subPath": "/sub/",\n    "tgBotEnable": false,\n    "tgBotToken": "",\n    ...\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/defaultSettings',
        summary: 'Return the computed default settings based on the request host. Useful to preview what a fresh install would use.',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/update',
        summary: 'Persist every setting at once. The body mirrors the shape returned by /all. Invalid values (bad ports, missing cert pairs, etc.) are rejected before write.',
        body: '{\n  "webPort": 2053,\n  "webBasePath": "/",\n  "subPort": 10882,\n  "subPath": "/sub/",\n  "tgBotEnable": false,\n  ...\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/updateUser',
        summary: 'Change the panel admin username and password. Requires the current credentials for verification. The session is refreshed with the new values on success.',
        params: [
          { name: 'oldUsername', in: 'body', type: 'string', desc: 'Current admin username.' },
          { name: 'oldPassword', in: 'body', type: 'string', desc: 'Current admin password.' },
          { name: 'newUsername', in: 'body', type: 'string', desc: 'Desired new username.' },
          { name: 'newPassword', in: 'body', type: 'string', desc: 'Desired new password.' },
        ],
        body: '{\n  "oldUsername": "admin",\n  "oldPassword": "admin",\n  "newUsername": "newadmin",\n  "newPassword": "newpass"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/restartPanel',
        summary: 'Restart the entire PHOENIX process after a 3-second grace period. The connection drops immediately; the panel comes back online ~5-10 seconds later.',
      },
      {
        method: 'GET',
        path: '/panel/api/setting/getDefaultJsonConfig',
        summary: 'Return the built-in default Xray JSON config template that ships with this panel version.',
      },
    ],
  },

  {
    id: 'api-tokens',
    title: 'API Tokens',
    description:
      'Manage Bearer tokens used for programmatic auth (bots, central panels acting on this node, CI). Each token has a unique name and an enabled flag — disable to revoke without deleting, delete to revoke permanently. Tokens are stored as SHA-256 hashes and the plaintext is returned only once, in the create response — it cannot be retrieved afterwards, so copy it then. A full-scope token can automate standard panel API operations, but it cannot access browser-session-only high-impact operations or manage API tokens/admin accounts itself.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/setting/apiTokens',
        summary: 'List every API token, enabled or not. The token value is never returned — only metadata. Requires an interactive superadmin browser session; Bearer tokens are refused.',
        response: '{\n  "success": true,\n  "obj": [\n    {\n      "id": 1,\n      "name": "default",\n      "enabled": true,\n      "createdAt": 1736000000\n    }\n  ]\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/apiTokens/create',
        summary: 'Mint a new API token. Name must be unique and 1-64 characters; the token string is server-generated and returned only in this response — it is stored hashed and cannot be retrieved later. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
        params: [
          { name: 'name', in: 'body', type: 'string', desc: 'Human-readable label, e.g. "central-panel-a".' },
        ],
        body: '{\n  "name": "central-panel-a"\n}',
        responseSchema: 'ApiTokenView',
        errorResponse: '{\n  "success": false,\n  "msg": "a token with that name already exists"\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/apiTokens/delete/:id',
        summary: 'Permanently delete a token. Any caller using it stops authenticating immediately. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Token row ID.' },
        ],
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/apiTokens/setEnabled/:id',
        summary: 'Toggle a token enabled/disabled without deleting it. Disabled tokens are rejected by checkAPIAuth on the next request. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Token row ID.' },
          { name: 'enabled', in: 'body', type: 'boolean', desc: 'New enabled state.' },
        ],
        body: '{\n  "enabled": false\n}',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/setting/cert/status',
        summary: 'Inspect the TLS certificate currently configured on the panel (subject, issuer, expiry, days left, self-signed flag).',
        response: '{\n  "success": true,\n  "obj": {\n    "configured": true,\n    "subject": "panel.example.com",\n    "daysLeft": 62\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/cert/issue',
        summary: "Issue a Let's Encrypt (RFC 8555 HTTP-01 on port 80, auto-renewed daily) or 1-year self-signed certificate and optionally apply its paths to the panel. Requires an interactive superadmin browser session; Bearer tokens are refused.",
        params: [
          { name: 'domain', in: 'body', type: 'string', desc: 'Hostname (or IP for self-signed) to issue for.' },
          { name: 'email', in: 'body', type: 'string', optional: true, desc: 'Optional ACME contact email.' },
          { name: 'mode', in: 'body', type: 'string', optional: true, desc: '"letsencrypt" (default) or "selfsigned".' },
          { name: 'applyToPanel', in: 'body', type: 'boolean', optional: true, desc: 'Save the new paths to webCertFile / webKeyFile (default true).' },
        ],
        body: '{\n  "domain": "panel.example.com",\n  "mode": "letsencrypt",\n  "applyToPanel": true\n}',
        response: '{\n  "success": true,\n  "obj": {\n    "configured": true,\n    "subject": "panel.example.com",\n    "daysLeft": 89\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/discord/test',
        summary: 'Send a verification embed to the configured Discord Webhook URL and/or Bot channel.',
        response: '{\n  "success": true\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/cloudBackup/run',
        summary: 'Immediately upload a database snapshot to the configured S3 / Cloudflare R2 / MinIO or WebDAV cloud storage and apply retention cleanup. Requires an interactive superadmin browser session; Bearer tokens are refused.',
        response: '{\n  "success": true,\n  "obj": {\n    "key": "phoenix-backups/x-ui-backup-20261019-120000.db"\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/setting/auditLogs',
        summary: 'List recent security audit log entries with optional actorType, module, and search filters.',
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/auditLogs/clear',
        summary: 'Clear all recorded security audit log entries. Requires an interactive superadmin browser session; Bearer tokens are refused.',
        response: '{\n  "success": true\n}',
      },
    ],
  },

  {
    id: 'xray-settings',
    title: 'Xray Settings',
    description:
      'Xray configuration template, outbound management, Warp/Nord integration, and config testing. All endpoints under /panel/api/xray.',
    endpoints: [
      {
        method: 'POST',
        path: '/panel/api/xray/',
        summary: 'Return the Xray config template (JSON string), available inbound tags, client reverse tags, and the configured outbound test URL in one response.',
        response: '{\n  "success": true,\n  "obj": {\n    "xraySetting": "{...raw xray config...}",\n    "inboundTags": "[\\"in-443-tcp\\"]",\n    "clientReverseTags": "[]",\n    "outboundTestUrl": "https://www.google.com/generate_204"\n  }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/getDefaultJsonConfig',
        summary: 'Return the built-in default Xray config shipped with the panel (identical to /panel/api/setting/getDefaultJsonConfig).',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/getOutboundsTraffic',
        summary: 'Return traffic statistics for every outbound. Each outbound shows up/down/total counters.',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/getXrayResult',
        summary: 'Return the most recent Xray process stdout/stderr output. Useful to check for startup errors or runtime warnings.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/update',
        summary: 'Save the Xray JSON config template and optionally the outbound test URL. Both are sent as form fields.',
        params: [
          { name: 'xraySetting', in: 'body (form)', type: 'string', desc: 'Full Xray JSON config template.' },
          { name: 'outboundTestUrl', in: 'body (form)', type: 'string', desc: 'URL used for outbound reachability tests. Defaults to https://www.google.com/generate_204.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/warp/:action',
        summary: 'Manage Cloudflare Warp integration. The action parameter selects the operation.',
        params: [
          { name: 'action', in: 'path', type: 'string', desc: 'data — return Warp stats (quota, remaining). del — delete Warp data. config — return current Warp config. reg — register a new Warp endpoint (sends privateKey, publicKey). regMasque — register a separate device enrolled for MASQUE and return its warp key pair, addresses and endpoint. license — set a Warp+ license key (sends license).' },
          { name: 'privateKey', in: 'body (form)', type: 'string', desc: 'Required when action=reg.' },
          { name: 'publicKey', in: 'body (form)', type: 'string', desc: 'Required when action=reg.' },
          { name: 'license', in: 'body (form)', type: 'string', desc: 'Required when action=license.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/nord/:action',
        summary: 'Manage NordVPN integration. The action parameter selects the operation.',
        params: [
          { name: 'action', in: 'path', type: 'string', desc: 'countries — list available countries. servers — list servers in a country (sends countryId). reg — get NordVPN credentials (sends token). setKey — store NordVPN API key (sends key). data — return current NordVPN connection data. del — delete NordVPN data.' },
          { name: 'countryId', in: 'body (form)', type: 'string', desc: 'Required when action=servers.' },
          { name: 'token', in: 'body (form)', type: 'string', desc: 'Required when action=reg.' },
          { name: 'key', in: 'body (form)', type: 'string', desc: 'Required when action=setKey.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/resetOutboundsTraffic',
        summary: 'Reset traffic counters for a specific outbound by tag.',
        params: [
          { name: 'tag', in: 'body (form)', type: 'string', desc: 'Outbound tag to reset (e.g. "proxy", "direct").' },
        ],
        body: 'tag=proxy',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/testOutbound',
        summary: 'Test an outbound configuration. Sends the outbound JSON (required), optionally all outbounds (to resolve sockopt.dialerProxy dependencies), and a mode flag.',
        params: [
          { name: 'outbound', in: 'body (form)', type: 'string', desc: 'JSON-encoded single outbound to test (required).' },
          { name: 'allOutbounds', in: 'body (form)', type: 'string', desc: 'JSON array of all outbounds — used to resolve dialerProxy chains.' },
          { name: 'mode', in: 'body (form)', type: 'string', desc: '"tcp" for a fast dial-only probe (parallel-safe). Default/empty uses a full HTTP probe through a temp xray instance.' },
        ],
        body: 'outbound={"protocol":"freedom","settings":{}}&mode=tcp',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/testOutbounds',
        summary: 'Test a batch of outbounds (max 50) through one shared temp xray instance. Returns an array of results in input order, each with the outbound tag, delay, HTTP status and a connect/TLS/TTFB timing breakdown.',
        params: [
          { name: 'outbounds', in: 'body (form)', type: 'string', desc: 'JSON array of outbound configs to test (required).' },
          { name: 'allOutbounds', in: 'body (form)', type: 'string', desc: 'JSON array of all outbounds — used to resolve dialerProxy chains.' },
          { name: 'mode', in: 'body (form)', type: 'string', desc: '"tcp" for fast dial-only probes (UDP-transport outbounds are still probed over HTTP). Default/empty routes a real HTTP request through each outbound.' },
        ],
        body: 'outbounds=[{"tag":"direct","protocol":"freedom","settings":{}}]&mode=http',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/direct-access/status',
        summary: 'Read-only Smart Direct status for local inbounds with a default WireGuard egress route. Returns location labels, inbound/outbound tags and cached health only; it never returns WireGuard keys or raw outbound settings and never changes routing.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/check',
        summary: 'Run a bounded health probe through every configured WireGuard egress and return the Smart Direct status. Guided setup uses this fresh evidence to find same-country backups. Uses temporary Xray probes only; it does not rewrite routes, restart Xray, change WireGuard settings, or move users between locations.',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/direct-access/failover-suggestions',
        summary: 'Read-only guided setup suggestions for enabled local inbounds with a fixed WireGuard route and no existing failover group. Uses only the inbound’s existing operator-owned label plus fresh cached health evidence: successful egress IP and matching observed country. Never infers a country from a tag, creates a group, changes traffic, routes, Xray, WireGuard, firewall, or kariz. A separate recent-auth POST is still required to stage any suggestion, and activation remains a separate proof-gated operation.',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/direct-access/failover-groups',
        summary: 'List staged and active explicit same-location WireGuard failover groups. The response contains route tags and health-operational state only; no WireGuard secrets are returned.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups',
        summary: 'Stage a same-location backup group without changing Xray. Requires an interactive recently reauthenticated superadmin session. The primary is derived from the selected inbound fixed WireGuard route; backups must be existing WireGuard tags.',
        params: [
          { name: 'location', in: 'body (json)', type: 'string', desc: 'Operator-confirmed logical location label (required, max 96 characters).' },
          { name: 'inboundTag', in: 'body (json)', type: 'string', desc: 'Local enabled inbound with exactly one fixed WireGuard route (required).' },
          { name: 'backupOutboundTags', in: 'body (json)', type: 'array', desc: 'One to eight distinct existing WireGuard outbound tags (required).' },
          { name: 'notifyOnFailover', in: 'body (json)', type: 'boolean', desc: 'Optional opt-in delivery to already-configured Telegram/Discord admin channels for actual transitions. No credentials are included.' },
        ],
        body: '{"location":"Germany","inboundTag":"in-de","backupOutboundTags":["windscribe-de-backup"],"notifyOnFailover":false}',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/activate',
        summary: 'Explicitly activate a staged group after probing every candidate. Requires successful egress IP evidence and the same observed country for every selected tag. Replaces only the selected fixed route with a reversible managed balancer; Xray hot-applies it when supported and otherwise performs a controlled restart. Later automatic switches use the balancer API only and do not restart Xray or touch WireGuard/firewall/kariz.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/deactivate',
        summary: 'Explicitly restore the original fixed primary route and remove the managed balancer. Refuses to overwrite a route that was edited outside Smart Direct. Requires an interactive recently reauthenticated superadmin session.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/return-primary',
        summary: 'Explicitly and safely return an active group to its original primary. Requires an interactive recently reauthenticated superadmin session, a fresh successful primary probe with an egress IP, and the group’s verified country. Changes only the running managed balancer; it does not restart Xray or touch WireGuard/firewall/kariz.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/notifications',
        summary: 'Enable or disable opt-in administrator alerts for one group. Requires an interactive recently reauthenticated superadmin session. It sends no test notification and never changes routes, balancers, Xray, WireGuard, firewall, or kariz.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
          { name: 'enabled', in: 'body (json)', type: 'boolean', desc: 'Whether actual automatic failovers and explicit safe primary returns may notify the already-configured Telegram/Discord admin channels.' },
        ],
        body: '{"enabled":true}',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/dry-run',
        summary: 'Probe an active group and simulate its original primary being unavailable. Returns the currently eligible same-country backup and per-candidate evidence without changing the running balancer, Xray template, process, WireGuard, firewall, kariz, or persistent group state.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/xray/direct-access/failover-groups/:id/events',
        summary: 'List the bounded operational timeline for one group: staging, activation, health-evidence conditions, cooldowns, automatic same-location switches, manual primary returns, and deactivation. Never returns WireGuard secrets or raw outbound settings.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
          { name: 'limit', in: 'query', type: 'number', desc: 'Optional event count, 1–100 (default 50).' },
        ],
      },
      {
        method: 'DELETE',
        path: '/panel/api/xray/direct-access/failover-groups/:id',
        summary: 'Delete an inactive staged group. Active groups must be explicitly deactivated first.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/direct-access/failover-groups/:id/del',
        summary: 'Compatibility alias for deleting an inactive staged same-location failover group. Active groups must be explicitly deactivated first.',
        params: [
          { name: 'id', in: 'path', type: 'number', desc: 'Failover group ID.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/xray/edge-access/status',
        summary: 'Legacy metadata-only Cloudflare Edge profiles. This read-only inventory remains for migration and cleanup; use /xray/tunnel-access/status for real panel-managed Cloudflare Tunnel state.',
        deprecated: true,
      },
      {
        method: 'POST',
        path: '/panel/api/xray/edge-access/profiles',
        summary: 'Retired. Metadata-only Edge staging does not create or supervise a Cloudflare Tunnel and is rejected. Create a named-tunnel connector and strict hostname route instead.',
        deprecated: true,
        params: [
          { name: 'inboundId', in: 'body (json)', type: 'integer', desc: 'Compatible local inbound ID (required).' },
          { name: 'hostname', in: 'body (json)', type: 'string', desc: 'Public proxied hostname under a controlled Cloudflare zone (required; hostname only, not URL or IP).' },
          { name: 'remark', in: 'body (json)', type: 'string', desc: 'Optional client-visible subscription label, up to 96 characters. Defaults to “Cloudflare edge”.' },
        ],
        body: '{"inboundId":1,"hostname":"edge.example.com","remark":"Cloudflare edge"}',
      },
      {
        method: 'DELETE',
        path: '/panel/api/xray/edge-access/inbounds/:inboundId/profiles/:profileId',
        summary: 'Remove one retired metadata-only Cloudflare Edge profile during migration. Requires an interactive recently reauthenticated superadmin session.',
        deprecated: true,
        params: [
          { name: 'inboundId', in: 'path', type: 'integer', desc: 'Inbound ID.' },
          { name: 'profileId', in: 'path', type: 'string', desc: 'Managed edge profile UUID.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/edge-access/inbounds/:inboundId/profiles/:profileId/del',
        summary: 'Compatibility alias for removing one retired metadata-only Cloudflare Edge profile during migration.',
        deprecated: true,
        params: [
          { name: 'inboundId', in: 'path', type: 'integer', desc: 'Inbound ID.' },
          { name: 'profileId', in: 'path', type: 'string', desc: 'Managed edge profile UUID.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/xray/tunnel-access/status',
        summary: 'List real panel-managed Cloudflare named-tunnel connector status, private-origin binding readiness, strict hostname routes, and compatible local Xray inbounds. Credentials are never included. A non-healthy connector is withheld from strict subscriptions rather than falling back to a server IP.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/install',
        summary: 'Download the pinned, checksum-verified cloudflared Linux binary into the panel-managed binary directory and start reconciliation. Requires an interactive recently reauthenticated superadmin session.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/connectors',
        summary: 'Store a Cloudflare named-tunnel UUID and its JSON credentials encrypted at rest. The credential is delivered only to the local cloudflared supervisor through an owner-only file and is never returned by this API. Requires an interactive recently reauthenticated superadmin session.',
        params: [
          { name: 'name', in: 'body (json)', type: 'string', desc: 'Local connector name.' },
          { name: 'tunnelId', in: 'body (json)', type: 'string', desc: 'Cloudflare named-tunnel UUID.' },
          { name: 'credentials', in: 'body (json)', type: 'string', desc: 'Named-tunnel credential JSON from Cloudflare (write-only).' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/connectors/:id',
        summary: 'Update a named-tunnel connector or replace its write-only credentials. Routes remain fail-closed while the local connector is restarted with the new configuration. Requires an interactive recently reauthenticated superadmin session.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Connector ID.' },
          { name: 'name', in: 'body (json)', type: 'string', desc: 'Local connector name.' },
          { name: 'tunnelId', in: 'body (json)', type: 'string', desc: 'Cloudflare named-tunnel UUID. Replacing it also requires replacement credentials.' },
          { name: 'credentials', in: 'body (json)', type: 'string', optional: true, desc: 'Optional replacement named-tunnel credential JSON (write-only). Omit to preserve the encrypted credential.' },
          { name: 'enabled', in: 'body (json)', type: 'boolean', desc: 'Whether the local connector should run. Disabled routes remain withheld from subscriptions.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/connectors/:id/del',
        summary: 'Delete an unassigned named-tunnel connector and stop its local cloudflared child. Connectors with strict routes must have those routes removed first. Requires an interactive recently reauthenticated superadmin session.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Connector ID.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/routes',
        summary: 'Create a strict Cloudflare hostname route for one compatible local TLS WebSocket/gRPC inbound. The panel moves that origin to loopback, restarts Xray, configures the local cloudflared ingress, and emits no direct subscription fallback. Requires an interactive recently reauthenticated superadmin session.',
        params: [
          { name: 'connectorId', in: 'body (json)', type: 'integer', desc: 'Enabled panel-managed connector ID.' },
          { name: 'inboundId', in: 'body (json)', type: 'integer', desc: 'Compatible local inbound ID.' },
          { name: 'hostname', in: 'body (json)', type: 'string', desc: 'Cloudflare hostname whose proxied CNAME points to the named tunnel.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/tunnel-access/routes/:id/del',
        summary: 'Remove a strict hostname route. Removing the final route for an inbound restores its recorded prior listener binding and restarts Xray. Requires an interactive recently reauthenticated superadmin session.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Strict route ID.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/balancerStatus',
        summary: 'Live state of routing balancers in the running core (RoutingService.GetBalancerInfo): current override and the targets the strategy prefers. Returns a map keyed by balancer tag.',
        params: [
          { name: 'tags', in: 'body (form)', type: 'string', desc: 'Comma-separated balancer tags to query (e.g. "b1,b2").' },
        ],
        body: 'tags=b1,b2',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/balancerOverride',
        summary: 'Force a balancer in the running core to always pick one outbound (RoutingService.OverrideBalancerTarget). Applied live without a restart; cleared automatically when Xray restarts.',
        params: [
          { name: 'tag', in: 'body (form)', type: 'string', desc: 'Balancer tag (required).' },
          { name: 'target', in: 'body (form)', type: 'string', desc: 'Outbound tag to force. Empty clears the override and returns control to the strategy.' },
        ],
        body: 'tag=b1&target=proxy',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/routeTest',
        summary: 'Ask the running core which outbound its router would pick for a synthetic connection (RoutingService.TestRoute). No traffic is sent.',
        params: [
          { name: 'domain', in: 'body (form)', type: 'string', desc: 'Target domain. Either domain or ip is required.' },
          { name: 'ip', in: 'body (form)', type: 'string', desc: 'Target IP. Either domain or ip is required.' },
          { name: 'port', in: 'body (form)', type: 'number', desc: 'Target port (optional).' },
          { name: 'network', in: 'body (form)', type: 'string', desc: '"tcp" (default) or "udp".' },
          { name: 'inboundTag', in: 'body (form)', type: 'string', desc: 'Simulate arrival on this inbound (optional).' },
          { name: 'protocol', in: 'body (form)', type: 'string', desc: 'Sniffed protocol such as http, tls, bittorrent (optional).' },
          { name: 'email', in: 'body (form)', type: 'string', desc: 'User attribution for user-based rules (optional).' },
        ],
        body: 'domain=example.com&port=443&network=tcp',
      },
      {
        method: 'GET',
        path: '/panel/api/xray/outbound-subs',
        summary: 'List all outbound subscriptions (remote URLs that supply additional outbounds), newest first.',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs',
        summary: 'Create an outbound subscription. The URL is fetched, parsed into outbounds with stable tags, and merged additively into the running Xray config.',
        params: [
          { name: 'remark', in: 'body (form)', type: 'string', desc: 'Optional display label.' },
          { name: 'url', in: 'body (form)', type: 'string', desc: 'Subscription URL (required). Must be a public http(s) address; private/internal targets are blocked unless allowPrivate is true.' },
          { name: 'tagPrefix', in: 'body (form)', type: 'string', desc: 'Prefix for generated outbound tags. Defaults to "sub<id>-".' },
          { name: 'updateInterval', in: 'body (form)', type: 'integer', desc: 'Seconds between auto-refreshes. Default 600.' },
          { name: 'enabled', in: 'body (form)', type: 'boolean', desc: 'Whether the subscription is active. Default true.' },
          { name: 'allowPrivate', in: 'body (form)', type: 'boolean', desc: 'Allow the URL to point at a private/internal/loopback address (localhost/LAN). Default false (SSRF guard blocks private targets).' },
          { name: 'prepend', in: 'body (form)', type: 'boolean', desc: 'Place this subscription\'s outbounds before the manual template outbounds (so one can become the default). Default false.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs/:id',
        summary: 'Update an existing outbound subscription by id. Accepts the same form fields as create.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Subscription id.' },
        ],
      },
      {
        method: 'DELETE',
        path: '/panel/api/xray/outbound-subs/:id',
        summary: 'Delete an outbound subscription by id.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Subscription id.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs/:id/del',
        summary: 'Delete an outbound subscription by id (POST alias of DELETE for axios-friendly clients).',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Subscription id.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs/:id/refresh',
        summary: 'Force an immediate re-fetch of the subscription and return the parsed outbounds. Signals Xray to reload.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Subscription id.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs/:id/move',
        summary: 'Reorder a subscription one step up or down in priority (controls its position in the merged outbounds).',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Subscription id.' },
          { name: 'dir', in: 'body (form)', type: 'string', desc: '"up" to raise priority, anything else to lower it.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/xray/outbound-subs/parse',
        summary: 'Preview a subscription URL: fetch and parse it into outbounds without persisting anything.',
        params: [
          { name: 'url', in: 'body (form)', type: 'string', desc: 'Subscription URL to preview (required).' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/xray/watchdog/status',
        summary: 'Return the current status of the Smart Outbound Auto-Failover Watchdog (active primary tag, candidates, failure counts, last failover).',
      },
      {
        method: 'POST',
        path: '/panel/api/xray/watchdog/check',
        summary: 'Immediately probe the active primary outbound and fail over to the fastest healthy candidate if unreachable.',
      },
    ],
  },

  {
    id: 'subscription',
    title: 'Subscription Server',
    description:
      'A separate HTTP/HTTPS server that serves proxy subscription links (standard, JSON, and Clash) to clients. The server listens on its own port (default 10882) and is configured in Settings → Subscription. Paths are configurable; defaults are shown below. All subscription endpoints set response headers for client apps to read traffic/expiry info.',
    subHeader: [
      { name: 'Subscription-Userinfo', desc: 'Traffic and expiry: <code>upload=N; download=N; total=N; expire=TS</code>' },
      { name: 'Profile-Title', desc: 'Base64-encoded subscription display name' },
      { name: 'Profile-Web-Page-Url', desc: 'Link to the subscription info page' },
      { name: 'Support-Url', desc: 'Support contact URL configured in settings' },
      { name: 'Profile-Update-Interval', desc: 'Suggested polling interval in minutes (e.g. <code>10</code>)' },
      { name: 'Announce', desc: 'Base64-encoded announcement string' },
      { name: 'Routing-Enable', desc: '<code>true</code> or <code>false</code> — whether routing rules are included' },
      { name: 'Routing', desc: 'Global routing rules for client apps that support them (e.g. Happ)' },
    ],
    endpoints: [
      {
        method: 'GET',
        path: '/{subPath}:subid',
        summary: 'Return base64-encoded subscription links for all enabled clients matching the subscription ID. When the request has an Accept: text/html header or ?html=1, renders a styled info page instead. Default path: /sub/:subid.',
        params: [
          { name: 'subid', in: 'path', type: 'string', desc: 'Client subscription ID.' },
        ],
      },
      {
        method: 'GET',
        path: '/{jsonPath}:subid',
        summary: 'Return subscription as a JSON array of proxy configs (one per enabled client). Only when JSON subscription is enabled in settings. Default path: /json/:subid.',
        params: [
          { name: 'subid', in: 'path', type: 'string', desc: 'Client subscription ID.' },
        ],
      },
      {
        method: 'GET',
        path: '/{clashPath}:subid',
        summary: 'Return subscription as a Clash/Mihomo-compatible YAML config, including configured global Clash routing rules. Only when Clash subscription is enabled in settings. Default path: /clash/:subid.',
        params: [
          { name: 'subid', in: 'path', type: 'string', desc: 'Client subscription ID.' },
        ],
      },
    ],
  },


  {
    id: 'resellers',
    title: 'Resellers (نمایندگی)',
    description:
      'Panel sub-accounts that own a slice of the panel: their own inbounds, their own clients, and two quotas (clients, traffic). Inbounds are attached by the admin via the Attach Inbound list — the reseller can only see/manage assigned inbounds. A reseller signs in with its own username/password on the same login page; its session reads <code>/panel/api/inbounds/*</code> and <code>/panel/api/reseller/*</code>, manages its clients under <code>/panel/api/clients/*</code> and reaches <code>/panel/api/auth/me</code> — inbound writes and everything else answer 403. The endpoints below are the admin-side management API under <code>/panel/api/resellers</code>; a wrong-owner access answers 403 with <code>inbound not found</code> / <code>client not found</code>.',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/resellers/list',
        summary:
          'Every reseller with its live usage snapshot: inbound/client counts, allocated and consumed traffic and quota flags. Read-only views include a warnings array when reconciliation is needed; quota decisions still fail closed.',
        response:
          '{\n  "success": true,\n  "obj": [\n    {\n      "reseller": { "id": 1, "username": "reseller1", "trafficLimit": 1099511627776, "clientLimit": 100, "clientLimit": 100 },\n      "inboundCount": 2,\n      "clientCount": 12,\n      "usedTraffic": 10737418240,\n      "allocatedTraffic": 549755813888\n    }\n  ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/reconciliation',
        summary:
          'Admin-only operational snapshot: counter incidents, in-flight poll markers, fallback files, traffic journals, dangling reseller client mappings and Xray API reachability. Read-only; never clears evidence.',
        response:
          '{\n  "success": true,\n  "obj": {\n    "available": true,\n    "danglingMappings": [],\n    "dbIncidents": [],\n    "inFlightPolls": [],\n    "fallbackFiles": [],\n    "xrayApi": { "port": 62789, "reachable": true },\n    "warnings": []\n  }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/reconciliation/repair',
        summary:
          'Interactive-superadmin-only, backup-first repair. Bearer tokens are refused. Dry-run by default; body { "confirm": "RECONCILE_COUNTER_INCIDENTS", "dryRun": false } archives dangling mappings, evidence and a stale update-maintenance marker before clearing eligible barriers. A marker with an Xray journal is retained for replay; traffic journals are never cleared and no service is stopped or restarted.',
        response:
          '{\n  "success": true,\n  "obj": { "dryRun": false, "backupDir": "/etc/x-ui/reconciliation-backups/20261126-220000.000", "archivedMappings": 1, "clearedIncidents": 1, "clearedPolls": 0, "movedFallbackFiles": 1 }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/get/:id',
        summary: 'One reseller with the same usage snapshot as the list endpoint.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/assignments',
        summary:
          'Ownership map for the admin UI: for every reseller, the inbound ids it owns and the client emails assigned to it directly. The display name and username are included so consumers (e.g. the clients page owner tags) can label the owner without a second request.',
        response:
          '{\n  "success": true,\n  "obj": [ { "resellerId": 1, "name": "Ali", "username": "ali", "inboundIds": [3, 4], "emails": ["user1", "user2"] } ]\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/report/:id',
        summary:
          'Full usage report of one reseller: usage snapshot and one row per client (quota, usage, attached inbounds).',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/report/:id/export',
        summary:
          'Download one reseller client report as CSV (UTF-8 with BOM, CRLF rows, RFC 4180 quoting; traffic in binary GB).',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/report/:id/sales',
        summary: 'Recorded account creations, initial traffic and self-declared prices by UTC period. Amounts are exact decimal strings in currency minor units; unknown historical prices are counted separately. Declarations are not verified payments.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' },
          { name: 'period', in: 'query', type: 'string', optional: true, desc: 'daily, monthly or yearly.' },
          { name: 'from', in: 'query', type: 'integer', optional: true, desc: 'Inclusive Unix milliseconds.' },
          { name: 'to', in: 'query', type: 'integer', optional: true, desc: 'Exclusive Unix milliseconds.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/report/:id/sales/export',
        summary: 'Export the recorded account creation report as CSV; accepts the same filters as the sales report.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/report/:id/sales/history',
        summary: 'List the latest 500 manually recorded historical sales, with their source reference and actor.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/report/:id/sales/history',
        summary: 'Administrator-only append of a historical sale. Records are self-reported, not verified payments. Reference must be unique for the reseller; check against recorded sales before importing.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' },
          { name: 'reference', in: 'body (json)', type: 'string', desc: 'Unique source reference.' },
          { name: 'source', in: 'body (json)', type: 'string', desc: 'Evidence or source description.' },
          { name: 'email', in: 'body (json)', type: 'string' },
          { name: 'soldAt', in: 'body (json)', type: 'integer', desc: 'Sale time in Unix milliseconds, not in the future.' },
          { name: 'trafficBytes', in: 'body (json)', type: 'integer', desc: 'Initial traffic allocation in bytes.' },
          { name: 'amountMinor', in: 'body (json)', type: 'integer', optional: true, desc: 'Declared amount in currency minor units; omit for unknown.' },
          { name: 'currency', in: 'body (json)', type: 'string', optional: true, desc: 'Currency code when an amount is supplied.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/export',
        summary:
          'Download the full resellers list with live usage numbers as CSV (UTF-8 with BOM; one row per reseller).',
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/transfer/:id',
        summary:
          'Export one reseller as a versioned portable JSON transfer. Current exports include sanitized, complete definitions for the reseller’s assigned inbounds plus explicitly assigned client configurations/attachments, so they can be restored on a new server. Reseller passwords, sessions, Telegram links, traffic counters, and payment or ledger history are intentionally excluded.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/transfer/import',
        summary:
          'Import a portable reseller JSON transfer. Current V3 files safely create missing inbound definitions under the importing administrator so they are visible in the destination panel, restore selected-reseller client/global/archive usage exactly, reuse only an identical destination inbound, and reject accounting or configuration conflicts instead of overwriting destination state. V1 and V2 files remain supported; V1 requires matching destination inbounds and older files cannot restore usage they did not contain. A new reseller gets a generated password returned once; existing destination reseller accounts and client records stay authoritative, and imports reject client ownership conflicts or attachments outside the transferred inbound set.',
        params: [{ name: 'transfer', in: 'body (json)', type: 'object', desc: 'A phoenix-reseller-transfer envelope returned by GET /panel/api/resellers/transfer/:id.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/add',
        summary:
          'Create a reseller. The password is hashed with bcrypt; a zero quota means "no limit". The username must differ from the panel admin and from every other reseller.',
        params: [
          { name: 'username', in: 'body (json)', type: 'string' },
          { name: 'password', in: 'body (json)', type: 'string' },
          { name: 'name', in: 'body (json)', type: 'string', optional: true },
          { name: 'comment', in: 'body (json)', type: 'string', optional: true },
          { name: 'enable', in: 'body (json)', type: 'boolean', optional: true, defaultValue: true },
          { name: 'trafficLimit', in: 'body (json)', type: 'integer', optional: true, desc: 'Bytes. Cap on the sum of the reseller client quotas.' },
          { name: 'clientLimit', in: 'body (json)', type: 'integer', optional: true },
          { name: 'expiryTime', in: 'body (json)', type: 'integer', optional: true, desc: 'Unix ms, 0 = never.' },
          { name: 'pricePerGb', in: 'body (json)', type: 'number', optional: true, desc: 'GB-based billing price. Cost = used GB × pricePerGb; balance = deposit − cost. 0 (default) disables billing.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/update/:id',
        summary: 'Update a reseller. Send an empty (or omitted) password to keep the stored one.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/del/:id',
        summary:
          'Delete a reseller. Its inbounds and clients stay on the panel and fall back to the admin; ownership mappings and the ledger are removed.',
        params: [{ name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/setEnable/:id',
        summary:
          'Enable or disable a reseller. Disabling also turns off every inbound it owns and invalidates its active sessions.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' },
          { name: 'enable', in: 'body (json)', type: 'boolean' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/resetPassword/:id',
        summary: 'Set a new password for a reseller and invalidate its sessions.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Reseller id.' },
          { name: 'password', in: 'body (json)', type: 'string' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/assignInbound',
        summary: 'Hand an inbound (with all of its clients) to a reseller.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'inboundId', in: 'body (json)', type: 'integer' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/unassignInbound',
        summary:
          'Return an inbound to the admin. Clients that only belonged to the reseller through this inbound go back with it; explicitly assigned clients stay.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'inboundId', in: 'body (json)', type: 'integer' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/assignInbounds',
        summary: 'Atomically add a batch of inbounds to a reseller; missing ids or an ownership conflict reject the whole batch.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/unassignInbounds',
        summary: 'Atomically remove a batch of inbound mappings for a reseller without changing inbound configuration.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/setInbounds',
        summary:
          'Atomically replace the reseller inbound assignment set. Send the complete multi-select (an empty inboundIds array clears only this reseller); conflicts with another reseller or missing ids reject the whole transaction.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'inboundIds', in: 'body (json)', type: 'integer[]', optional: true },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/assignClients',
        summary: 'Atomically add explicit client visibility mappings for a reseller.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'emails', in: 'body (json)', type: 'string[]' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/unassignClients',
        summary: 'Atomically remove explicit client visibility mappings without deleting clients or inbound attachments.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'emails', in: 'body (json)', type: 'string[]' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/assignClient',
        summary:
          'Assign a single client (by email) to a reseller. Used for clients that live on a shared inbound owned by the admin.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'email', in: 'body (json)', type: 'string' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/unassignClient',
        summary: 'Remove an explicit client assignment.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'email', in: 'body (json)', type: 'string' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/balance',
        summary:
          'Top up (positive amount) or settle (negative amount) a reseller balance and append the movement to its ledger. A withdrawal cannot push the balance below zero.',
        params: [
          { name: 'resellerId', in: 'body (json)', type: 'integer' },
          { name: 'amount', in: 'body (json)', type: 'number' },
          { name: 'comment', in: 'body (json)', type: 'string', optional: true },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/profile',
        summary: 'The signed-in reseller own profile and live usage snapshot.',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/branding',
        summary: 'Update the signed-in reseller own brand name, logo, accent color, visual theme, and optional custom subscription domain. Branding is shown in the reseller workspace and public registration/deposit pages.',
        params: [
          { name: 'brandName', in: 'body (json)', type: 'string', optional: true },
          { name: 'brandLogo', in: 'body (json)', type: 'string', optional: true },
          { name: 'brandColor', in: 'body (json)', type: 'string', optional: true },
          { name: 'brandTheme', in: 'body (json)', type: 'string', optional: true },
          { name: 'subDomain', in: 'body (json)', type: 'string', optional: true },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/stats',
        summary: 'Same payload as /panel/api/reseller/profile — alias used by the reseller dashboard.',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/report',
        summary: 'The signed-in reseller own usage/billing report (clients + ledger).',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/report/export',
        summary:
          'Download the signed-in reseller own client report as CSV (UTF-8 with BOM, CRLF rows, RFC 4180 quoting; traffic in binary GB).',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/sales',
        summary: 'The signed-in reseller’s recorded account creations and initial traffic by UTC period.',
        params: [
          { name: 'period', in: 'query', type: 'string', optional: true, desc: 'daily, monthly or yearly.' },
          { name: 'from', in: 'query', type: 'integer', optional: true, desc: 'Inclusive Unix milliseconds.' },
          { name: 'to', in: 'query', type: 'integer', optional: true, desc: 'Exclusive Unix milliseconds.' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/sales/export',
        summary: 'Export the signed-in reseller’s account creation report as CSV; accepts the same filters as the sales report.',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/password',
        summary:
          'Change the signed-in reseller own password. The old password is verified first; the session is cleared afterwards because the login epoch is bumped.',
        params: [
          { name: 'oldPassword', in: 'body (json)', type: 'string' },
          { name: 'newPassword', in: 'body (json)', type: 'string' },
        ],
      },
      {
        method: 'GET',
        path: '/panel/api/auth/me',
        summary:
          'Identity of the caller, so the SPA can render the right navigation: <code>role</code> is <code>admin</code> or <code>reseller</code>.',
        response:
          '{\n  "success": true,\n  "obj": { "role": "reseller", "username": "reseller1", "name": "Ali", "stat": { "clientCount": 12 } }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/revokeSub/:email',
        summary: 'Revoke and regenerate the subscription token (subId) for the client across all attached inbounds.',
        params: [{ name: 'email', in: 'path', type: 'string' }],
      },
      {
        method: 'GET',
        path: '/panel/api/clients/templates',
        summary: 'List all reusable client plan templates.',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/templates/add',
        summary: 'Create a reusable client plan template.',
      },
      {
        method: 'POST',
        path: '/panel/api/clients/templates/update/:id',
        summary: 'Update an existing client plan template.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/clients/templates/del/:id',
        summary: 'Delete a client plan template.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/tickets',
        summary: 'List all reseller support tickets (admin only).',
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/tickets/:id',
        summary: 'Get a reseller support ticket and its message thread (admin only).',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/tickets/:id/reply',
        summary: 'Post an admin reply to a reseller support ticket.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/tickets/:id/close',
        summary: 'Close a reseller support ticket (admin only).',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/orders',
        summary: 'List processed payment webhook orders (admin only).',
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/orders/process',
        summary: 'Manually process an idempotent payment order (reseller deposit, quota top-up, or client renewal).',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/tickets',
        summary: 'List the signed-in reseller own support tickets.',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/tickets/:id',
        summary: 'Get a support ticket and its message thread owned by the signed-in reseller.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/tickets/create',
        summary: 'Open a new support ticket as the signed-in reseller.',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/tickets/:id/reply',
        summary: 'Post a reply to a support ticket owned by the signed-in reseller.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/tickets/:id/close',
        summary: 'Close a support ticket owned by the signed-in reseller.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'GET',
        path: '/panel/api/resellers/vouchers',
        summary: 'List all reseller wallet gift/voucher codes.',
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/vouchers/create',
        summary: 'Create a new single-use or multi-use reseller wallet/traffic gift voucher code.',
      },
      {
        method: 'POST',
        path: '/panel/api/resellers/vouchers/delete/:id',
        summary: 'Delete a reseller gift voucher code by ID.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/vouchers/redeem',
        summary: 'Redeem a gift/voucher code to credit the signed-in reseller wallet balance and/or traffic quota.',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/notifications',
        summary:
          "The signed-in reseller's in-panel notification feed (newest first) with the unread count. Rows carry a kind (quota80, quota95, quota_out, climit80, climit_max, expiry_soon, expired) and a JSON params map for localized rendering.",
        params: [{ name: 'limit', in: 'query', type: 'integer', optional: true, desc: 'Maximum rows to return (default 50).' }],
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/notifications/read',
        summary: 'Flag one notification (body id > 0) or every unread notification (id omitted/0) of the signed-in reseller as read.',
        params: [{ name: 'id', in: 'body (json)', type: 'integer', optional: true, desc: 'Notification id, or 0/omitted to mark all as read.' }],
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/telegram/link',
        summary: 'Issue a fresh one-time Telegram link code for the signed-in reseller; sending "/start reseller_<code>" to the panel bot binds their Telegram chat.',
        response: '{\n  "success": true,\n  "obj": { "code": "a1b2c3d4e5f60718", "expiresAt": 1761000000000, "botUsername": "phoenix_panel_bot" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/telegram/unlink',
        summary: 'Detach the signed-in reseller Telegram account from the panel bot.',
      },
      {
        method: 'GET',
        path: '/panel/api/reseller/signup/templates',
        summary: 'List plan templates whose inbound assignments are all owned by the signed-in reseller; only these templates can be offered through public registration links.',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/signup/link',
        summary: 'Generate a signed registration link, valid for 30 days, for one eligible template. The link creates a client under the reseller and enforces client and traffic quotas.',
        params: [{ name: 'templateId', in: 'body (json)', type: 'integer' }],
        response: '{\\n  "success": true,\\n  "obj": { "token": "signed-token", "expiresAt": 1799999999999 }\\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/reseller/deposit/link',
        summary: 'Generate a signed public wallet top-up link for the signed-in reseller. The link expires after one year and is available while public checkout is enabled.',
      },
      {
        method: 'POST',
        path: '/panel/api/server/checkHost',
        summary: 'Run an Iran & international Check-Host TCP port or ICMP ping reachability test against a target host or host:port.',
      },
      {
        method: 'GET',
        path: '/panel/api/setting/admins',
        summary: 'List all panel admin accounts and their RBAC roles/permissions (interactive superadmin browser session only; Bearer tokens are refused).',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/admins/create',
        summary: 'Create a new panel admin account with an RBAC role and granular permissions. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
      },
      {
        method: 'POST',
        path: '/panel/api/setting/admins/update/:id',
        summary: 'Update a panel admin account RBAC role, permissions, or status. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
      {
        method: 'POST',
        path: '/panel/api/setting/admins/delete/:id',
        summary: 'Delete a secondary panel admin account. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused.',
        params: [{ name: 'id', in: 'path', type: 'integer' }],
      },
    ],
  },

  {
    id: 'reseller-deposit',
    title: 'Reseller Wallet Top-up (Public)',
    description: 'Anonymous wallet deposit checkout using a signed reseller link. A pending reseller_deposit order is credited only after the existing HMAC-verified payment webhook confirms its amount.',
    endpoints: [
      {
        method: 'GET',
        path: '/api/reseller-deposit/info',
        summary: 'Fetch the reseller display name, configured payment currency, and optional white-label brand details for a signed top-up link.',
        params: [{ name: 'ref', in: 'query', type: 'string', desc: 'Signed reseller deposit token.' }],
      },
      {
        method: 'POST',
        path: '/api/reseller-deposit/order',
        summary: 'Create a pending wallet deposit order for an amount between 0.01 and 1,000,000. Up to 10 pending orders per reseller are allowed.',
        params: [
          { name: 'ref', in: 'query', type: 'string', desc: 'Signed reseller deposit token.' },
          { name: 'amount', in: 'body (json)', type: 'number', desc: 'Deposit amount in configured checkout currency.' },
        ],
        body: '{ "amount": 25.00 }',
      },
      {
        method: 'GET',
        path: '/api/reseller-deposit/status',
        summary: 'Poll the payment state of an order owned by the reseller referenced by the signed link.',
        params: [
          { name: 'ref', in: 'query', type: 'string', desc: 'Signed reseller deposit token.' },
          { name: 'orderId', in: 'query', type: 'string', desc: 'Order ID returned by the order endpoint.' },
        ],
      },
    ],
  },
  {
    id: 'reseller-signup',
    title: 'Reseller Signup (Public)',
    description: 'Anonymous customer registration from a signed, expiring reseller invitation. Each link is bound to one reseller and one plan template; current reseller activity, inbound ownership, and quotas are revalidated at submission.',
    endpoints: [
      {
        method: 'GET',
        path: '/api/reseller-signup/info',
        summary: 'Get the reseller display name, optional white-label brand details, and safe public plan details for a registration token.',
        params: [{ name: 'ref', in: 'query', type: 'string', desc: 'Signed invitation token.' }],
      },
      {
        method: 'POST',
        path: '/api/reseller-signup/register',
        summary: 'Register a new client using the invitation plan. Duplicate identifiers are rejected and reseller client/traffic limits are checked before client creation.',
        params: [
          { name: 'ref', in: 'query', type: 'string', desc: 'Signed invitation token.' },
          { name: 'email', in: 'body (json)', type: 'string', desc: 'Unique client email/account identifier.' },
        ],
        body: '{ "email": "customer@example.com" }',
      },
    ],
  },
  {
    id: 'checkout',
    title: 'Client Checkout (Public)',
    description:
      'Anonymous, link-based client checkout. A signed per-client ref token (issued via /panel/api/clients/checkout-link/:email) authorizes every call; no panel session is required. Orders are recorded as pending and completed by the payment webhook.',
    endpoints: [
      {
        method: 'GET',
        path: '/api/checkout/info',
        summary: 'Fetch the linked client status (enabled/expiry/quota/used) and the checkout pricing for the public page.',
        params: [{ name: 'ref', in: 'query', type: 'string', desc: 'Signed checkout link token.' }],
        response: '{\n  "success": true,\n  "obj": { "email": "alice@example.com", "enabled": true, "expiryTime": 1735689600000, "totalBytes": 53687091200, "up": 1024, "down": 4096, "currency": "USD", "pricePerGb": 0.8, "pricePerMonth": 4 }\n}',
        errorStatus: 403,
        errorResponse: '{ "success": false, "msg": "invalid or expired checkout link" }',
      },
      {
        method: 'POST',
        path: '/api/checkout/order',
        summary: 'Create a pending order for the linked client: extra traffic (gb) and/or renewal months (each = 30 days). Max 10 pending orders per client; amount must be > 0.',
        params: [
          { name: 'ref', in: 'query', type: 'string', desc: 'Signed checkout link token.' },
          { name: 'gb', in: 'body (json)', type: 'integer', optional: true, desc: 'Extra traffic in GB (0-10000).' },
          { name: 'months', in: 'body (json)', type: 'integer', optional: true, desc: 'Renewal months, 30 days each (0-36).' },
        ],
        body: '{ "gb": 20, "months": 1 }',
        response: '{\n  "success": true,\n  "obj": { "orderId": "co_a1b2c3d4e5f60718", "amount": 20, "currency": "USD", "gatewayUrl": "https://pay.example.com/invoice?id=co_a1b2c3d4e5f60718&amount=20&ref=alice@example.com" }\n}',
      },
      {
        method: 'GET',
        path: '/api/checkout/status',
        summary: 'Poll one order payment state for the linked client; orders that belong to another client report "unknown".',
        params: [
          { name: 'ref', in: 'query', type: 'string', desc: 'Signed checkout link token.' },
          { name: 'orderId', in: 'query', type: 'string', desc: 'Order id from the order call.' },
        ],
        response: '{ "success": true, "obj": "pending" }',
      },
    ],
  },

  {
    id: 'openvpn',
    title: 'OpenVPN revocation',
    description: 'Explicit superadmin revocation of an OpenVPN client. The endpoint removes the current certificate fingerprint from the daemon allowlist and kills managed sessions after validating their numeric client IDs. It does not prove final traffic or release quota.',
    endpoints: [
      {
        method: 'POST',
        path: '/panel/api/openvpn/revoke',
        summary: 'Revoke one client on every managed OpenVPN daemon generation. Requires an interactive superadmin browser session plus a recent password confirmation; Bearer tokens are refused. A conflict response means the operation is incomplete and quota must not be released.',
        params: [
          { name: 'email', in: 'body (json)', type: 'string', desc: 'Client certificate CN (email).' },
        ],
        body: '{ "email": "alice@example.com" }',
        response: '{ "success": true, "msg": "authorization revoked and current sessions confirmed terminated; verify final usage before quota changes" }',
        errorResponse: '{ "success": false, "msg": "revocation incomplete; verify sessions and accounting before releasing quota" }',
      },
    ],
  },

  {
    id: 'security-operations',
    title: 'Sessions, recovery codes, and webhooks',
    description: 'All endpoints in this section require an interactive superadmin browser session and reject API bearer tokens. Mutating endpoints additionally require a password-confirmed recent authentication (valid for 10 minutes); call POST /reauth first when necessary.',
    endpoints: [
      { method: 'GET', path: '/panel/api/setting/sessions', summary: 'List the current administrator’s tracked browser sessions. Legacy pre-upgrade cookies remain valid until normal expiry but are not retroactively listed.' },
      { method: 'POST', path: '/panel/api/setting/sessions/revoke/:id', summary: 'Revoke one tracked browser session immediately.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/setting/recoveryCodes/regenerate', summary: 'Invalidate unused recovery codes and return ten new high-entropy codes once. Only hashes are stored.' },
      { method: 'GET', path: '/panel/api/setting/webhooks', summary: 'List configured webhook destinations without exposing signing secrets.' },
      { method: 'POST', path: '/panel/api/setting/webhooks/create', summary: 'Create an HTTPS-only, SSRF-checked webhook subscription. The HMAC signing secret is returned once and stored encrypted.', body: '{ "name": "security-events", "url": "https://events.example.com/phoenix", "events": ["security.login.success", "audit.mutation"] }' },
      { method: 'POST', path: '/panel/api/setting/webhooks/delete/:id', summary: 'Delete a webhook subscription and its queued deliveries.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/setting/webhooks/setEnabled/:id', summary: 'Enable or disable a webhook subscription without deleting its configuration.', params: [{ name: 'id', in: 'path', type: 'number' }, { name: 'enabled', in: 'body', type: 'boolean' }] },
      { method: 'GET', path: '/panel/api/setting/webhooks/deliveries', summary: 'List durable webhook delivery status, attempts, HTTP response status, and redacted error information.' },
      { method: 'POST', path: '/panel/api/setting/webhooks/deliveries/:id/replay', summary: 'Queue one durable delivery for a fresh retry.', params: [{ name: 'id', in: 'path', type: 'number' }] },
    ],
  },

  {
    id: 'phase-c-fleet',
    title: 'Phase C fleet control plane',
    description: 'Opt-in outbound Node Agent enrollment, immutable fleet template revisions, explicit staged deployment/rollback, and provider-neutral managed tunnel contracts. Read endpoints work for authenticated administrators. Every mutation requires a recently reauthenticated interactive superadmin; copied API bearer tokens are refused. Bootstrap and rotating agent credentials are returned exactly once and are never returned by reads.',
    endpoints: [
      { method: 'GET', path: '/panel/api/fleet/templates', summary: 'List opt-in fleet templates and their current revisions.' },
      { method: 'GET', path: '/panel/api/fleet/templates/:id', summary: 'Read one template with its immutable revision history and canonical desired-state documents.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/templates', summary: 'Create an enabled fleet template at immutable revision 1. The document only permits labels, inbound-sync policy, and managed-tunnel IDs.', body: '{ "name": "de-fra-edge", "description": "Frankfurt edge", "document": { "schemaVersion": 1, "labels": { "region": "de-fra" }, "node": { "inboundSyncMode": "all" }, "managedTunnelIds": [] } }' },
      { method: 'POST', path: '/panel/api/fleet/templates/:id/disable', summary: 'Pause or resume desired-state delivery from a template without mutating its immutable revision history.', params: [{ name: 'id', in: 'path', type: 'number' }], body: '{ "enabled": false }' },
      { method: 'POST', path: '/panel/api/fleet/templates/:id/revisions', summary: 'Append a new immutable canonical configuration revision. Creating a revision does not deploy it.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/templates/:id/deploy', summary: 'Stage one existing revision to an explicit canary/cohort list of enabled enrollments. No implicit all-node rollout occurs.', params: [{ name: 'id', in: 'path', type: 'number' }], body: '{ "revision": 2, "enrollmentIds": [4, 9] }' },
      { method: 'POST', path: '/panel/api/fleet/templates/:id/rollback', summary: 'Explicitly target a prior immutable revision to selected enrolled agents; it uses the same safe staged machinery as deploy.', params: [{ name: 'id', in: 'path', type: 'number' }], body: '{ "revision": 1, "enrollmentIds": [4] }' },
      { method: 'GET', path: '/panel/api/fleet/pools', summary: 'List reusable fleet cohorts, optional template bindings, and their enrollment IDs.' },
      { method: 'POST', path: '/panel/api/fleet/pools', summary: 'Create a reusable canary or regional pool. Bind templateId to reject accidental deployments of a different template.', body: '{ "name": "fra-canary", "templateId": 2, "enrollmentIds": [4, 9], "enabled": true }' },
      { method: 'POST', path: '/panel/api/fleet/pools/:id', summary: 'Replace a pool’s membership/binding and enabled state.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/pools/:id/delete', summary: 'Delete a fleet cohort without deleting its agents, assignments, template history, or legacy nodes.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'GET', path: '/panel/api/fleet/enrollments', summary: 'List fleet agent enrollment health, non-secret capability metadata, credential expiry, and desired/applied assignment state.' },
      { method: 'POST', path: '/panel/api/fleet/enrollments', summary: 'Create a one-time outbound Agent bootstrap enrollment. Optionally link it to an existing legacy node without changing the node transport. The bootstrap token is returned once.', body: '{ "name": "fra-agent-1", "nodeId": 3 }' },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/installer', summary: 'Invalidate an unused bootstrap token and return a reviewed local installer script. The panel never dials the node, stores SSH credentials, or executes this script. The script only downloads a checksum-verified official PHOENIX release over HTTPS, enrolls once, then writes a token-free systemd unit.', params: [{ name: 'id', in: 'path', type: 'number' }], body: '{ "panelUrl": "https://panel.example.com/panel-base", "certSha256": "optional-base64-certificate-sha256" }' },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/update', summary: 'Queue one enrolled official-update-capable agent as an explicit initial canary. The panel pins the latest numeric official release tag and matching architecture-specific SHA-256 at queue time. A post-restart check-in must attest the pinned version before the update is verified, and a recent superadmin must explicitly review that health before selecting another agent or cohort. This route has no request body and accepts no URL, binary, version, arguments, environment, upload, or script.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/enrollments/update/cohort', summary: 'Queue a later explicit cohort of 1-5 enrolled agents after a healthy initial canary for the same pinned release was explicitly reviewed. The sole body field is the selected enrollmentIds list. All selected agents must declare the canary architecture; the panel copies only that reviewed canary’s pinned tag and SHA-256. Repeating an identical selection returns the persisted cohort and never selects or updates another agent.', body: '{ "enrollmentIds": [12, 15, 18] }' },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/update/recover', summary: 'Explicitly request recovery for one reachable agent from only its verified fixed local pre-update backup. The request has no body and cannot select or supply a binary, URL, artifact, path, command, arguments, environment, or script. An offline/non-booting node requires local operator recovery.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/update/review', summary: 'Record recent-superadmin review of one healthy post-restart verified or locally recovered canary. This only opens the gate for a separately selected next agent; it never starts another update.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/rotate', summary: 'Rotate a live agent credential and return the replacement once. The current agent must be updated before its next check-in.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/enrollments/:id/disable', summary: 'Disable or re-enable an enrollment. A reachable disabled agent receives a terminal response, stops managed connectors, and receives no desired state; offline nodes need local isolation.', params: [{ name: 'id', in: 'path', type: 'number' }], body: '{ "enabled": false }' },
      { method: 'GET', path: '/panel/api/fleet/tunnels', summary: 'List provider-neutral managed tunnel endpoint contracts without exposing provider configuration.' },
      { method: 'POST', path: '/panel/api/fleet/tunnels', summary: 'Create a managed tunnel endpoint. Target hosts are limited to localhost/private IPs and providerConfig is encrypted at rest. The built-in cloudflared adapter expects tunnelId plus Cloudflare credential JSON under credentials; the agent chooses its locally configured executable, never the panel.', body: '{ "name": "app-public", "provider": "cloudflared", "publicHostname": "app.example.com", "targetHost": "127.0.0.1", "targetPort": 3000, "protocol": "http", "providerConfig": { "tunnelId": "11111111-1111-4111-8111-111111111111", "credentials": { "AccountTag": "…", "TunnelSecret": "…", "TunnelID": "11111111-1111-4111-8111-111111111111" } }, "enabled": true }' },
      { method: 'POST', path: '/panel/api/fleet/tunnels/:id', summary: 'Update an endpoint contract. Omit providerConfig to retain a stored encrypted provider configuration.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/fleet/tunnels/:id/delete', summary: 'Delete an unused managed tunnel endpoint contract.', params: [{ name: 'id', in: 'path', type: 'number' }] },
    ],
  },

  {
    id: 'phase-b-integrations',
    title: 'Phase B integrations',
    description: 'DNS-01 profiles, secure Prometheus scraping, cached routing-list catalogs, and per-administrator dashboard preferences. Certificate and catalog mutations require an interactive superadmin with recent authentication; secrets are never returned after storage.',
    endpoints: [
      { method: 'GET', path: '/metrics', summary: 'Prometheus/OpenMetrics scrape endpoint. Send a Bearer token with legacy read/full access or granular metrics:read capability; responses expose only operational metrics.' },
      { method: 'GET', path: '/panel/api/metrics', summary: 'Authenticated API alias for the Prometheus scrape endpoint; use basePath/metrics for normal Prometheus scrape configuration.' },
      { method: 'GET', path: '/sso/oidc/login', summary: 'Begin standards-based OIDC Authorization Code + PKCE sign-in. Redirects the browser to the configured provider.' },
      { method: 'GET', path: '/sso/oidc/callback', summary: 'OIDC redirect callback. Validates state, nonce, issuer, audience, expiry, and signed ID token before creating a panel session.' },
      { method: 'GET', path: '/sso/oidc/status', summary: 'Return whether an administrator enabled generic OIDC sign-in, without exposing provider configuration.' },
      { method: 'GET', path: '/panel/api/dashboard/preference', summary: 'Return the signed-in administrator’s dashboard layout, hidden widgets, and refresh interval.' },
      { method: 'POST', path: '/panel/api/dashboard/preference', summary: 'Save the signed-in administrator’s dashboard layout and refresh interval. Bearer tokens are refused.', body: '{ "layout": ["resources", "services", "network", "info"], "hiddenWidgets": ["safety"], "refreshSeconds": 5 }' },
      { method: 'GET', path: '/dashboard/preference', summary: 'Route-registration alias for the dashboard preference read endpoint; clients should use /panel/api/dashboard/preference.' },
      { method: 'POST', path: '/dashboard/preference', summary: 'Route-registration alias for the dashboard preference write endpoint; clients should use /panel/api/dashboard/preference.' },
      { method: 'GET', path: '/panel/api/setting/cert/dns-profiles', summary: 'List DNS-01 certificate profiles without revealing provider credentials.' },
      { method: 'POST', path: '/panel/api/setting/cert/dns-profiles', summary: 'Create a manual or Cloudflare DNS-01 profile. Cloudflare credentials are encrypted at rest.', body: '{ "name": "wildcard", "domains": ["example.com", "*.example.com"], "provider": "cloudflare", "providerToken": "shown-once", "applyToPanel": true, "enabled": true }' },
      { method: 'POST', path: '/panel/api/setting/cert/dns-profiles/:id', summary: 'Update a DNS-01 certificate profile. Leaving providerToken empty preserves a stored credential.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/setting/cert/dns-profiles/:id/issue', summary: 'Issue or renew a DNS-01 certificate. Manual profiles return required _acme-challenge TXT values; Cloudflare profiles complete automatically.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/setting/cert/dns-profiles/:id/complete', summary: 'After publishing returned manual DNS TXT records, verify propagation and complete the pending ACME order.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/setting/cert/dns-profiles/:id/delete', summary: 'Delete a DNS-01 certificate profile; managed certificate files are left untouched for explicit operator review.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'GET', path: '/panel/api/setting/oidc', summary: 'Return generic OIDC provider configuration without exposing the stored client secret.' },
      { method: 'POST', path: '/panel/api/setting/oidc', summary: 'Configure or disable a standards-compliant OIDC provider, optional domain allow-list, auto-provisioning policy, and safe group-to-role mappings. Requires recent interactive superadmin authentication.' },
      { method: 'GET', path: '/panel/api/xray/rule-sets', summary: 'List cached rule-set catalogs. Pass entries=true to include normalized, reviewable entries.' },
      { method: 'GET', path: '/panel/api/xray/rule-sets/:id', summary: 'Read one cached routing-list catalog and its entries.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/xray/rule-sets', summary: 'Create a HTTPS-only, SSRF-protected remote domain or IP rule-set catalog.', body: '{ "name": "private-networks", "url": "https://example.com/rules.txt", "kind": "ip", "enabled": true, "refreshMinutes": 360 }' },
      { method: 'POST', path: '/panel/api/xray/rule-sets/:id', summary: 'Update catalog metadata and refresh cadence.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/xray/rule-sets/:id/refresh', summary: 'Fetch, validate, normalize, and atomically replace the cached entries while retaining the last good cache on failure.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'DELETE', path: '/panel/api/xray/rule-sets/:id', summary: 'Delete one cached rule-set catalog.', params: [{ name: 'id', in: 'path', type: 'number' }] },
      { method: 'POST', path: '/panel/api/xray/rule-sets/:id/del', summary: 'Axios-friendly alias for deleting one cached rule-set catalog.', params: [{ name: 'id', in: 'path', type: 'number' }] },
    ],
  },

  {
    id: 'websocket',
    title: 'WebSocket',
    description:
      'Real-time status updates via WebSocket. Connect once at <code>ws://<panel>/ws</code> to receive a stream of JSON messages without polling. Requires an authenticated session cookie (Bearer token auth is not supported). Each message has a <code>type</code> field that identifies the payload shape.',
    endpoints: [
      {
        method: 'GET',
        path: '/ws',
        summary: 'Upgrade an HTTP connection to a WebSocket. Requires an authenticated session cookie (Bearer token auth is not supported here). Returns 101 Switching Protocols on success. The server then pushes JSON messages described below.',
      },
      {
        method: 'WS',
        path: '→ type: status',
        summary: 'Server health snapshot pushed every 2 seconds. Contains CPU, memory, swap, disk, network IO, load, and Xray state — same shape as <code>GET /panel/api/server/status</code>.',
        response: '{\n  "type": "status",\n  "data": { "cpu": 12.5, "mem": { "current": 2147483648, "total": 8589934592 }, "xray": { "state": "running" } }\n}',
      },
      {
        method: 'WS',
        path: '→ type: xrayState',
        summary: 'Xray process state change. Fired when Xray starts, stops, or encounters an error.',
        response: '{\n  "type": "xrayState",\n  "data": "running"\n}',
      },
      {
        method: 'WS',
        path: '→ type: notification',
        summary: 'In-panel toast notification. Fired on Xray stop/restart, DB import, panel restart, etc.',
        response: '{\n  "type": "notification",\n  "title": "Xray service restarted",\n  "body": "Xray has been restarted successfully",\n  "severity": "success"\n}',
      },
      {
        method: 'WS',
        path: '→ type: invalidate',
        summary: 'Instructs the UI to re-fetch a resource. Fired when another admin session modifies data (e.g. toggling inbound enable).',
        response: '{\n  "type": "invalidate",\n  "resource": "inbounds"\n}',
      },
    ],
  },
  {
    id: 'salesbot',
    title: 'Reseller Sales Bot',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/salesbot/config',
        summary: 'Get the authenticated tenant (reseller or primary admin) sales bot configuration. Never returns the plaintext bot token.',
        response: '{\n  "success": true,\n  "obj": { "resellerId": 1, "enabled": false, "botTokenSet": false, "freeTrialEnabled": false, "trialTrafficGb": 1, "trialDurationHours": 24, "trialDeviceLimit": 1 }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/config',
        summary: 'Save the authenticated tenant sales bot configuration. Non-empty botToken is encrypted with AES-256-GCM before storage.',
        body: '{\n  "enabled": true,\n  "botToken": "123456:ABC...",\n  "adminChatId": 123456789,\n  "supportUsername": "@support",\n  "freeTrialEnabled": true,\n  "trialTrafficGb": 2,\n  "trialDurationHours": 24,\n  "trialDeviceLimit": 1\n}',
        response: '{\n  "success": true,\n  "obj": { "resellerId": 1, "enabled": true, "botTokenSet": true }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/plans',
        summary: 'List sales plans belonging to the authenticated tenant.',
        params: [
          { name: 'enabledOnly', in: 'query', type: 'boolean', desc: 'Filter to enabled plans only.' },
        ],
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/plans',
        summary: 'Create a new sales plan owned by the authenticated tenant.',
        body: '{\n  "name": "Monthly 50GB",\n  "price": 150000,\n  "durationDays": 30,\n  "trafficGb": 50,\n  "deviceLimit": 2,\n  "enabled": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "name": "Monthly 50GB" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/plans/:id',
        summary: 'Update an existing sales plan owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Plan ID.' },
        ],
        body: '{\n  "name": "Monthly 60GB",\n  "price": 180000,\n  "durationDays": 30,\n  "trafficGb": 60,\n  "deviceLimit": 2,\n  "enabled": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "name": "Monthly 60GB" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/plans/:id/del',
        summary: 'Delete a sales plan owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Plan ID.' },
        ],
        response: '{\n  "success": true,\n  "obj": { "deleted": true }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/orders',
        summary: 'List orders belonging to the authenticated tenant.',
        params: [
          { name: 'status', in: 'query', type: 'string', desc: 'Optional order status filter.' },
        ],
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/orders/:id/approve',
        summary: 'Atomically approve a pending sales order (credits wallet on wallet_topup orders). Prevents double approval.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Order ID.' },
        ],
        body: '{\n  "note": "verified receipt"\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "approved" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/orders/:id/reject',
        summary: 'Reject a pending sales order.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Order ID.' },
        ],
        body: '{\n  "note": "invalid receipt"\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "rejected" }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/customers',
        summary: 'List Telegram customers belonging to the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/customers/:id/wallet',
        summary: 'Atomically credit or debit a tenant customer wallet and append a SalesWalletTx ledger entry.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Customer ID.' },
        ],
        body: '{\n  "delta": 100000,\n  "reason": "manual adjustment"\n}',
        response: '{\n  "success": true,\n  "obj": { "customer": {}, "tx": {} }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/stats',
        summary: 'Get aggregated sales statistics for the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": { "totalOrders": 0, "approvedOrders": 0, "approvedRevenue": 0, "activeCustomers": 0, "trialCount": 0 }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/discounts',
        summary: 'List discount codes belonging to the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/discounts',
        summary: 'Create a new discount code owned by the authenticated tenant.',
        body: '{\n  "code": "SAVE20",\n  "discountType": "percent",\n  "value": 20,\n  "minOrderAmount": 50000,\n  "maxUses": 100,\n  "expiresAt": 0,\n  "enabled": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "code": "SAVE20" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/discounts/:id',
        summary: 'Update an existing discount code owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Discount code ID.' },
        ],
        body: '{\n  "code": "SAVE25",\n  "discountType": "percent",\n  "value": 25,\n  "enabled": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "code": "SAVE25" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/discounts/:id/del',
        summary: 'Delete a discount code owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Discount code ID.' },
        ],
        response: '{\n  "success": true,\n  "obj": { "deleted": true }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/referrals',
        summary: 'Get referral program configuration and metrics for the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": { "bonusAmount": 0, "enabled": false, "totalReferred": 0, "totalRewarded": 0, "recentReferrers": [] }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/broadcasts',
        summary: 'List scheduled and historical broadcasts for the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/broadcasts',
        summary: 'Create a draft or scheduled broadcast message for the authenticated tenant customers.',
        body: '{\n  "message": "Scheduled maintenance tonight",\n  "scheduledAt": 0\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "draft" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/broadcasts/:id/cancel',
        summary: 'Cancel a pending or in-flight broadcast owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Broadcast ID.' },
        ],
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "cancelled", "cancelRequested": true }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/payments/status',
        summary: 'Get payment gateway status and processed webhook count for the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": { "enabled": false, "provider": "", "processedEvents": 0 }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/payments/verify',
        summary: 'Verify a payment webhook HMAC-SHA256 signature in constant time.',
        body: '{\n  "payload": "{}",\n  "signature": "abc...",\n  "secret": "webhook-secret"\n}',
        response: '{\n  "success": true,\n  "obj": { "valid": false }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/my-services',
        summary: 'List a buyer services with subscription URL and QR payload for the My Services bot menu.',
        params: [
          { name: 'customerId', in: 'query', type: 'integer', desc: 'Customer ID.' },
          { name: 'subBaseUrl', in: 'query', type: 'string', desc: 'Optional subscription base URL.' },
        ],
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/orders/renew',
        summary: 'Create a one-click renewal order (optionally paid atomically from the customer wallet).',
        body: '{\n  "customerId": 1,\n  "planId": 1,\n  "clientEmail": "user1",\n  "payFromWallet": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "approved" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/orders/topup',
        summary: 'Create an extra traffic/time top-up order priced from tenant settings.',
        body: '{\n  "customerId": 1,\n  "clientEmail": "user1",\n  "extraGb": 10,\n  "extraDays": 7,\n  "payFromWallet": true\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "type": "extra_topup" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/orders/:id/receipt',
        summary: 'Submit a card-to-card receipt reference for manual admin approval.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Order ID.' },
        ],
        body: '{\n  "receiptRef": "TX-123456"\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "pending_review" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/payments/webhook/:provider',
        summary: 'Receive and idempotently settle a signed payment provider webhook.',
        params: [
          { name: 'provider', in: 'path', type: 'string', desc: 'Payment provider name (zarinpal, telegram_stars, crypto).' },
        ],
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "approved" }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/tickets',
        summary: 'List support tickets owned by the authenticated tenant.',
        params: [
          { name: 'status', in: 'query', type: 'string', desc: 'Optional ticket status filter.' },
        ],
        response: '{\n  "success": true,\n  "obj": []\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/tickets',
        summary: 'Create a lightweight in-bot support ticket for a tenant customer.',
        body: '{\n  "customerId": 1,\n  "subject": "Connection help",\n  "message": "Need assistance"\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "open" }\n}',
      },
      {
        method: 'POST',
        path: '/panel/api/salesbot/tickets/:id/reply',
        summary: 'Reply to (and optionally close) a support ticket owned by the authenticated tenant.',
        params: [
          { name: 'id', in: 'path', type: 'integer', desc: 'Ticket ID.' },
        ],
        body: '{\n  "reply": "Please refresh your subscription link.",\n  "close": false\n}',
        response: '{\n  "success": true,\n  "obj": { "id": 1, "status": "answered" }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/reports/financial',
        summary: 'Get daily, monthly, total, and per-plan financial summary for the authenticated tenant.',
        response: '{\n  "success": true,\n  "obj": { "dailyOrders": 0, "dailyRevenue": 0, "monthlyOrders": 0, "monthlyRevenue": 0, "totalOrders": 0, "totalRevenue": 0, "byPlan": [] }\n}',
      },
      {
        method: 'GET',
        path: '/panel/api/salesbot/wallet/ledger',
        summary: 'Get paginated append-only wallet transaction ledger for the authenticated tenant.',
        params: [
          { name: 'customerId', in: 'query', type: 'integer', desc: 'Optional customer ID filter.' },
          { name: 'page', in: 'query', type: 'integer', desc: 'Page number (1-based).' },
          { name: 'pageSize', in: 'query', type: 'integer', desc: 'Items per page (1-100).' },
        ],
        response: '{\n  "success": true,\n  "obj": { "items": [], "total": 0, "page": 1, "pageSize": 20 }\n}',
      },
    ],
  },
  {
    id: 'smart-dns',
    title: 'Smart DNS',
    endpoints: [
      {
        method: 'GET',
        path: '/panel/api/smart-dns/status',
        summary: 'Return live Smart DNS, cache, SNI proxy, and per-client counters.',
      },
      {
        method: 'GET',
        path: '/panel/api/smart-dns/config',
        summary: 'Return the current Smart DNS and SNI proxy configuration.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/config',
        summary: 'Save and live-reload the Smart DNS and SNI proxy configuration.',
      },
      {
        method: 'GET',
        path: '/panel/api/smart-dns/packs',
        summary: 'List all built-in sanctioned site packs with domain counts and enabled status.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/packs/toggle',
        summary: 'Enable or disable a built-in sanctioned site pack.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/custom',
        summary: 'Add one or more custom sanctioned domains.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/custom/remove',
        summary: 'Remove a domain from custom or uploaded lists.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/upload',
        summary: 'Upload a .txt, .list, or .csv domain list file.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/external/reload',
        summary: 'Fetch and reload domains from an allowlisted HTTPS external list URL.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/test',
        summary: 'Test whether a hostname matches active Smart DNS rules.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/clients',
        summary: 'Create a new DoH client token.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/clients/toggle',
        summary: 'Enable or disable a DoH client token.',
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/clients/delete',
        summary: 'Delete a DoH client token.',
      },
      {
        method: 'GET',
        path: '/panel/api/smart-dns/clients/:id/mobileconfig',
        summary: 'Download an iOS/macOS DNS configuration profile (.mobileconfig) for a client token.',
        params: [
          { name: 'id', in: 'path', type: 'string', desc: 'Client token.' },
        ],
      },
      {
        method: 'POST',
        path: '/panel/api/smart-dns/whitelist',
        summary: 'Update the CIDR IP whitelist for optional UDP/53 access.',
      },
      {
        method: 'GET',
        path: '/panel/api/smart-dns/relay-script',
        summary: 'Generate a tailored Iran Edge Relay setup script.',
      },
    ],
  },
];
