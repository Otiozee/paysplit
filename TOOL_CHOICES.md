# Tool choices

This document records why the backend looks the way it does. It is intentionally
opinionated: every dependency has to justify the operational and security cost it
adds.

## Go + standard library HTTP

The assessment is a money-movement API where explicit control over transport,
timeouts, error envelopes and middleware matters more than framework ergonomics.
Go 1.22's `net/http` method patterns cover every route without a router
dependency, keep the binary small, and make the request lifecycle obvious to a
reviewer. The trade-off is writing a little more glue (JSON decoding, pagination,
middleware chaining) — all of which lives in `internal/httpx` and is reused.

## SQLite via `modernc.org/sqlite`

A pure-Go SQLite driver keeps the build CGO-free. That matters here because the
evaluation environment has no C toolchain headers; it also produces a portable
single binary and a trivially reproducible database file. WAL mode,
`busy_timeout`, immediate write transactions and foreign keys are enabled in the
DSN so concurrent requests behave predictably.

SQLite is a deliberate scope decision: one instance handles the assessment load
and keeps the data model inspectable. The repository layer is isolated
(`internal/store`) and uses plain `database/sql`, so moving to PostgreSQL later
is a driver/query change rather than a domain rewrite. The scheduler job lock and
in-process rate limiter are the two places that would need Redis when scaling
horizontally.

## Opaque sessions instead of JWT

Sessions are random 32-byte tokens stored only as HMAC-SHA256 hashes with a
server-side pepper. Logout and password reset revoke server state immediately;
there is no window where a stolen JWT remains valid until expiry. The database
stores expiry and user-agent/IP metadata for auditing. This is simpler to secure
correctly than rolling JWT rotation in a three-day build.

## Money as integer minor units

All amounts are `int64` minor units (kobo). Percentages are integer basis points.
`internal/money` handles formatting, parsing, basis-point application and
overflow-safe multiplication. This avoids floating-point drift in allocations and
makes the floor-rounding rule in the split engine explicit and testable.

## Double-entry ledger, derived balances

Balances are not columns that get incremented in place. Every movement writes
balanced debit/credit entries against coded accounts; balances are `SUM` queries.
`PostEntries` refuses unbalanced journals. This makes refunds, reversals and
reconciliation auditable and prevents the classic "balance says one thing,
history says another" failure. Wallet and salary balances are therefore correct
even after failures or duplicate webhooks.

## Two-phase payouts + scheduler

The split engine commits rule evaluation, ledger effects, transactions and
`pending` transfer rows in one database transaction. It then calls the payment
provider after commit. If the process dies between those steps, the transfer
remains pending and the scheduler reconciles it. Provider references are fixed at
creation time and reused for retries, preventing duplicate payouts. The
reconciler also retries automatic splits for confirmed salary payments that never
got an execution (for example after a crash), and it emits monthly split summaries
once per user and period.

## HePaid adapter with a local simulator fallback

HePaid is the supplied payment sandbox. The adapter implements virtual accounts,
bank resolution, transfers, pay-ins and webhook verification against its live dev
contract (Bearer auth, camelCase envelopes, minor units, idempotency keys).

A deterministic in-process simulator exists for two reasons: the API must be
testable without network access, and reviewers should be able to run the full
salary → split → payout flow out of the box. The simulator is not a mock of the
service layer; it is a `payment.Provider` implementation selected by configuration,
so production code paths are exercised.

## Dojah adapter + sandbox KYC

Dojah fits the Nigerian BVN/NIN requirement and has a simple REST surface. The
sandbox KYC provider mirrors the same state machine (submission → OTP → liveness
result) with predictable inputs (`123456` OTP, 11-digit IDs), so onboarding and
financial gating can be demonstrated without credentials. Identity numbers are
encrypted with AES-256-GCM before storage and never returned; only a last-four
mask is exposed.

## ZeptoMail SMTP

The brief supplies ZeptoMail SMTP credentials. A tiny standard-library SMTP sender
avoids an email SDK and supports both plain-text and multipart-alternative
messages. With `EMAIL_PROVIDER=log`, verification/reset links are emitted as
structured logs for local development; templates never interpolate untrusted HTML.

## Hand-written PDF writer

Receipts and PDF statements need to be downloadable without introducing a large
PDF dependency or CGO. `internal/pdf` emits a single-page PDF with the standard
Helvetica font and escaped text. It is intentionally small: the authoritative
record is the transaction row, and the PDF is a presentation artifact. CSV
statements use `encoding/csv`.

## Security choices

- bcrypt cost 12 for passwords, with a dummy-hash comparison on unknown accounts
  to reduce login timing signals.
- Email verification and password-reset tokens are random, stored hashed, expire,
  and are single-use.
- Session and reset tokens are HMAC-peppered; identity data is AES-GCM encrypted.
- JSON decoding rejects unknown fields and enforces a body cap.
- Per-IP token-bucket rate limits on global and auth routes.
- Every financial action re-checks email verification and approved KYC in the
  service layer, not just the handler.
- Provider webhooks verify HMAC signatures and are stored idempotently before
  processing.
- Admin routes require a database-backed role; customers cannot reach them.

## Testing strategy

The suite favours fast, deterministic end-to-end service tests over mocks: it
creates a real SQLite database, runs the sandbox providers, and asserts ledger
balances, execution statuses, refunds and API gating. This catches the failures
that actually matter in a split engine — wrong balances, duplicate execution,
stuck pending transfers — rather than testing framework wiring.
