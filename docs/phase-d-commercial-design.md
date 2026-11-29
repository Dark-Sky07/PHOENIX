# Phase D — Commercial foundation

Phase D provides the commercial boundary for PHOENIX: a customer-facing portal
and shop, a durable multi-channel notification system, and a controlled addon
catalog. It is deliberately separate from the administrator and reseller
sessions. No customer account can acquire panel, reseller, node, fleet, or
runtime authority.

## Delivery model

The first delivery establishes the shared, production-safe primitives for all
three areas. Customer self-service is built around a durable customer identity,
product catalogue and immutable order snapshot. Delivery is an outbox rather
than work performed in a browser request. Addons are curated signed manifests,
not executable uploads.

The catalogue is intentionally explicit: a product is linked to a reviewed
client template and has a fixed, integer-minor-unit price and ISO-like currency
code. An order snapshots the product version before payment. A future price or
template change cannot alter an already-created order.

## Customer portal and shop

* Customer accounts are independent of administrator and reseller accounts.
  Passwords are bcrypt hashes; session values are high-entropy opaque tokens
  stored only as SHA-256 digests. Sessions have expiry, a login epoch and a
  revocation path.
* Portal APIs are public only where necessary (registration, login, catalogue)
  and use their own cookie name and CSRF proof. Unsafe cookie-authenticated
  calls require same-origin validation and an account-session CSRF token.
* A customer can see only their own account, services, orders, notification
  preferences and support information. The portal never returns a panel
  password, API token, server credential, fleet enrollment token or another
  customer’s subscription data.
* Products use a reviewed `UserTemplate` reference. Prices are represented as
  integer minor units, never floating point. Orders retain an immutable product
  snapshot, amount and currency before any payment hand-off.
* Payment confirmation is idempotent. It moves an order into a durable
  fulfillment queue; browser requests and webhook handlers do not provision a
  VPN identity directly. Fulfillment is claimed with a bounded lease and can
  be inspected/retried by an operator.

## Multi-channel notifier

Notifier delivery is an opt-in durable outbox with email, Telegram and SMS
channels. A destination has a verified state, an encrypted value at rest and a
non-reversible lookup digest. A delivery holds a redacted, bounded rendered
message and attempt state; credentials, passwords, recovery codes, subscription
secrets and raw payment material must never be placed in an outbox payload.

Channel adapters have fixed contracts. SMTP uses configured panel settings;
Telegram uses the configured bot; and SMS uses an approved provider adapter.
The panel does not accept a per-message endpoint, URL, script, command,
provider credential or arbitrary header. Retries use a bounded exponential
backoff, a lease prevents duplicate work across panel processes, and failures
remain visible for operator review.

## Curated signed addon platform

The addon platform starts as a curated signed catalogue. This is the selected
operating model because it permits a useful lifecycle without turning the panel
into a remote-code-execution surface.

* Publishers are explicitly approved and identified by an Ed25519 public key.
* A release manifest is canonicalized, bounded, signature-verified and
  immutable once published. The displayable manifest includes only declarative
  metadata, version, compatible panel range, fixed capabilities and an
  integrity digest.
* Capability names are a closed allow-list. Installation creates a durable
  approval record; activation is always an explicit administrator action.
* This initial platform **does not** accept or execute code, archives, native
  binaries, URLs, shell commands, arguments, environments or install scripts.
  It is therefore safe to ship before future reviewed built-in integrations
  are connected to declared capabilities.
* A release can be retired, but historical installation and audit evidence is
  retained. An administrator cannot replace a published manifest in place.

## Operational controls

All administrator writes remain behind the existing authenticated panel API,
CSRF middleware and recent interactive superadmin requirement for sensitive
operations. Customer, notifier and addon mutations are audit events. All
collections are bounded and pagination/retention are mandatory on operational
views.
