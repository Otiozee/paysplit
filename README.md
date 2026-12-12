# PaySplit API

PaySplit is a salary auto-splitting backend: a user receives salary into a dedicated
virtual account and PaySplit automatically routes it to savings wallets and saved
beneficiaries according to ordered rules. The service keeps a double-entry ledger,
handles provider retries/reconciliation, and exposes separate user and admin APIs.

This repository is the complete Go implementation of the assessment backend.

## Highlights

- Email/password auth with opaque session tokens, email verification, password reset
  and profile management.
- BVN/NIN KYC with OTP and liveness steps, provider status mapping, and financial
  gating (email verification + approved KYC).
- Dedicated salary virtual account provisioned through the payment provider.
- Wallets, beneficiaries with bank-account resolution, and ordered split rules.
- Deterministic split engine: percentage of the original salary or fixed amounts,
  fixed-rule skip on insufficient funds, remainder retained, automatic once per
  salary payment and idempotent manual `Run Now`.
- Two-phase payouts: ledger effects and transfer rows commit first, provider calls
  happen afterwards, and a scheduler reconciles pending transfers.
- Double-entry ledger with derived balances, reversals/refunds, receipts (PDF),
  statements (CSV and PDF), and searchable transaction history.
- Dashboard aggregates for the current period: salary received, total allocated,
  total wallet balance, remaining salary, and next expected salary/split date.
- Monthly split summary emails, deduplicated per user and period.
- Admin API: overview totals, user inspection, salary transactions, execution
  history, audit logs, and idempotent admin salary pay-ins.
- HePaid provider adapter, Dojah KYC adapter, and production-shaped offline
  sandboxes for both.
- Hardened HTTP layer: JSON envelope, request IDs, security headers, CORS,
  per-IP rate limits, body limits, role checks, and structured logs.

## Stack

| Concern | Choice |
| --- | --- |
| Language | Go 1.26 |
| HTTP | standard library `net/http` (1.22 method routing) |
| Database | SQLite via `modernc.org/sqlite` (pure Go, no CGO) |
| Passwords | `golang.org/x/crypto/bcrypt` (cost 12) |
| Sessions | random opaque tokens, HMAC-peppered hashes in DB |
| Secrets at rest | AES-256-GCM box for identity numbers |
| Email | SMTP (ZeptoMail) or stdout logger |
| PDF | small dependency-free writer in `internal/pdf` |

No CGO is required. All build commands must set `CGO_ENABLED=0` (the `Makefile`
and `Dockerfile` already do).

## Quick start

```sh
cp .env.example .env      # or use the included local .env
make run                  # loads .env, starts http://localhost:8080
```

The database and schema are created automatically at `DATABASE_PATH`. The admin
account from `ADMIN_EMAIL`/`ADMIN_PASSWORD` is bootstrapped on first start.

Health checks:

```sh
curl localhost:8080/healthz
curl localhost:8080/readyz
```

### Offline vs real provider

- `PAYMENT_PROVIDER=sandbox` runs a deterministic in-process payment simulator.
  `KYC_PROVIDER=sandbox` runs a simulated BVN/NIN + OTP flow locally; it does
  not verify real identity or perform liveness.
- `PAYMENT_PROVIDER=hepaid` uses the HePaid dev sandbox. Provide
  `HEPAID_SECRET_KEY` and `HEPAID_WEBHOOK_SECRET`.
- `KYC_PROVIDER=dojah` uses Dojah's sandbox for BVN/NIN, selfie matching and
  liveness. Configure sandbox credentials and
  `DOJAH_BASE_URL=https://sandbox.dojah.io`. The `/v1/kyc` request requires
  `selfieImage` as base64. Use Dojah's sandbox test IDs (NIN `70123456789`,
  BVN `22222222222`) and a provider-approved sandbox selfie, not real identity
  data.
- `EMAIL_PROVIDER=log` prints delivered mail to stdout; `smtp` sends it. In
  `APP_ENV=development`, the log provider also prints email bodies so local
  verification and password-reset links are usable. Treat those links as
  passwords and never share the development logs. Email bodies are not logged
  outside development.

The included `.env` is ignored by git and contains local sandbox credentials.

### Example flow

```sh
# Register
curl -sX POST localhost:8080/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"firstName":"Ada","lastName":"Okafor","email":"ada@example.com","password":"Passw0rd123","country":"NG","phone":"+2348012345678"}'

# In the make run terminal, copy the token from the development email body.
# Verify with that token before continuing:
curl -sX POST localhost:8080/v1/auth/verify-email \
  -H 'Content-Type: application/json' \
  -d '{"token":"REAL_TOKEN_FROM_DEVELOPMENT_EMAIL_LOG"}'

# Log in and copy data.token from the response into TOKEN
curl -sX POST localhost:8080/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"ada@example.com","password":"Passw0rd123"}'

# Submit KYC and confirm the sandbox OTP
curl -sX POST localhost:8080/v1/kyc -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"idType":"bvn","idNumber":"12345678901","firstName":"Ada","lastName":"Okafor","dob":"1990-01-01"}'
curl -sX POST localhost:8080/v1/kyc/verify-otp -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"otp":"123456"}'

# Provision the salary account
curl -sX POST localhost:8080/v1/salary-account -H "Authorization: Bearer $TOKEN"

# Create a wallet and copy its data.id from the response
curl -sX POST localhost:8080/v1/wallets -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"Savings","category":"savings"}'

# Create an active rule using the returned wallet ID
curl -sX POST localhost:8080/v1/split-rules -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"Savings","destinationType":"wallet","destinationId":"WALLET_ID","allocationMethod":"percentage","percentage":10,"priority":1,"status":"active"}'

# Admin pay-in (amount is minor units: 60000000 = NGN 600,000).
# Sign in using ADMIN_EMAIL/ADMIN_PASSWORD from .env and use data.token as ADMIN_TOKEN.
curl -sX POST localhost:8080/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"ADMIN_EMAIL","password":"ADMIN_PASSWORD"}'

# Use the user ID from the registration response.
curl -sX POST localhost:8080/v1/admin/payins -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"userId":"USER_ID","amount":60000000}'
```

Replace `TOKEN`, `ADMIN_TOKEN`, `WALLET_ID`, `USER_ID`, `ADMIN_EMAIL` and
`ADMIN_PASSWORD` with the actual values from your local responses and `.env`.
Text such as `YOUR_USER_TOKEN` is a placeholder, not a valid token. If an
account was registered but not verified, request a fresh link with
`POST /v1/auth/resend-verification` and use the token from the newly logged
email; each new link invalidates the previous one.

## API overview

All responses use one envelope:

```json
{ "success": true, "data": {}, "meta": { "requestId": "...", "page": {} } }
{ "success": false, "error": { "code": "email_not_verified", "message": "..." } }
```

Pagination is `?limit=&offset=`; lists return `meta.page`.

### Auth & profile

| Method | Path | Notes |
| --- | --- | --- |
| POST | `/v1/auth/register` | creates unverified user, emails link |
| GET/POST | `/v1/auth/verify-email` | link token or JSON `{token}` |
| POST | `/v1/auth/resend-verification` | rate limited |
| POST | `/v1/auth/login` | returns bearer token |
| POST | `/v1/auth/logout` | revokes current session |
| POST | `/v1/auth/forgot-password` | always returns success |
| POST | `/v1/auth/reset-password` | token + new password |
| GET | `/v1/me` | current user |
| PATCH | `/v1/me` | name, country, phone |
| POST | `/v1/me/password` | current + new password |
| PUT | `/v1/me/salary-day` | `{ "salaryDay": 25 }` |
| PATCH | `/v1/me/notifications` | email/security prefs |
| GET | `/v1/dashboard` | onboarding + balances summary |

### KYC

| Method | Path | Notes |
| --- | --- | --- |
| GET | `/v1/kyc` | status + next step |
| GET | `/v1/kyc/liveness` | provider and required KYC request fields |
| POST | `/v1/kyc` | BVN/NIN submission |
| POST | `/v1/kyc/verify-otp` | provider OTP |

### Money configuration

| Method | Path | Notes |
| --- | --- | --- |
| GET/POST | `/v1/salary-account` | details / provision |
| GET | `/v1/salary-account/payments` | confirmed receipts |
| GET/POST | `/v1/wallets` | list / create |
| GET/PATCH | `/v1/wallets/{id}` | details / edit |
| GET | `/v1/wallets/{id}/transactions` | activity |
| POST | `/v1/wallets/{id}/move-to-salary` | requires `Idempotency-Key` |
| GET | `/v1/banks` | supported banks |
| GET | `/v1/beneficiaries/resolve` | `?bankCode=&accountNumber=` |
| GET/POST | `/v1/beneficiaries` | list / create |
| GET/PATCH/DELETE | `/v1/beneficiaries/{id}` | details / edit / archive |
| GET | `/v1/beneficiaries/{id}/transfers` | transfer history |
| GET/POST | `/v1/split-rules` | list / create |
| GET/PATCH/DELETE | `/v1/split-rules/{id}` | details / edit / delete |
| GET | `/v1/me/export` | authenticated JSON personal-data download |

### Splits & money movement

| Method | Path | Notes |
| --- | --- | --- |
| POST | `/v1/splits/preview` | `{ "baseAmount": 600000 }` |
| POST | `/v1/splits/run-now` | idempotent manual split |
| GET | `/v1/splits/executions` | history |
| GET | `/v1/splits/executions/{id}` | rule-level breakdown |
| GET | `/v1/transfers/{id}` | payout status |
| GET | `/v1/transactions` | filters: `type,status,q,destinationId,from,to` |
| GET | `/v1/transactions/{id}` | details + ledger entries + transfer |
| GET | `/v1/transactions/{id}/receipt` | PDF receipt |
| GET | `/v1/statements` | CSV statement |
| GET | `/v1/statements/pdf` | PDF statement |
| GET | `/v1/notifications` | list + unread count |
| POST | `/v1/notifications/{id}/read` | mark one |
| POST | `/v1/notifications/read-all` | mark all |

### Admin

All admin routes require a user with role `admin`.

| Method | Path |
| --- | --- |
| GET | `/v1/admin/me` |
| GET | `/v1/admin/overview` |
| GET | `/v1/admin/users` |
| GET | `/v1/admin/users/{id}` (user, salary account, wallets, beneficiaries, rules, executions) |
| POST | `/v1/admin/users/{id}/run-split` |
| GET | `/v1/admin/salary-transactions` |
| GET | `/v1/admin/executions` |
| GET | `/v1/admin/audit-logs` |
| POST | `/v1/admin/payins` |
| GET | `/v1/admin/payins/{id}` |

### Webhooks

| Method | Path |
| --- | --- |
| POST | `/v1/webhooks/hepaid` (verified `t=…,v1=…` HMAC) |
| GET | `/v1/webhooks/hepaid/return` |
| POST | `/v1/webhooks/kyc` |

## Split engine semantics

Rules execute by `priority` ascending, then `created_at` ascending.

- **Percentage** rules use the original confirmed salary amount as their base; the
  base is not reduced as earlier rules execute. Amounts use integer basis points
  and floor rounding, so allocations never exceed available funds.
- **Fixed** rules execute only when the full requested amount is available. If it
  is not, the rule is recorded as skipped with reason `insufficient_funds` and the
  engine continues with later rules.
- Any unallocated salary stays in the salary account as the execution remainder.
- An execution is `successful` when every applicable allocation succeeds,
  `partially_completed` when at least one succeeds and another is skipped/failed,
  `failed` when nothing succeeds, and `pending` while transfers await confirmation.
- Automatic execution happens once per salary payment (enforced by a unique
  partial index). Manual `Run Now` executes against the remaining unallocated
  salary and is protected by an idempotency key.
- Payouts are created as `pending` transfers inside the same transaction that
  posts ledger effects; the provider is called after commit. Failures refund the
  salary account and write reversal entries. A scheduler reconciles unsettled
  transfers using provider state and the same idempotency references.

## Ledger model

Balances are never stored as mutable columns; they are derived from entries.
Credit-positive liability accounts represent user funds.

| Account | Type | Meaning |
| --- | --- | --- |
| `platform:provider_clearing` | asset | funds held at the provider |
| `platform:beneficiary_payable` | liability | payout committed but not settled |
| `platform:fee_expense` / `platform:fee_income` | expense/income | provider fees |
| `salary:<id>` | liability | user's unallocated salary |
| `wallet:<id>` | liability | user's wallet balance |

Examples:

- Salary receipt: debit clearing, credit salary.
- Wallet allocation: debit salary, credit wallet.
- Beneficiary payout committed: debit salary, credit payable.
- Payout success: debit payable, credit clearing (+ fee expense).
- Payout failure: debit payable, credit salary (reversal transaction).
- Wallet back to salary: debit wallet, credit salary.

`store.PostEntries` rejects unbalanced journals, and every transaction references
a unique public reference.

## Sandbox behaviour

The offline payment simulator is deterministic:

- Virtual accounts derive an account number from the reference hash (prefix `90`).
- Transfer account numbers ending in `9` fail, ending in `0` stay pending (the
  scheduler later settles them), anything else succeeds. Provider references are
  suffixed `#f`/`#p`/`#s` so reconciliation is stateful.
- Sandbox KYC accepts an 11-digit BVN/NIN, OTP `123456`, rejects identifiers
  ending in `000`, and can auto-approve with `KYC_SANDBOX_AUTO=true`.

## Configuration

See `.env.example` for the full list. Important values:

| Variable | Purpose |
| --- | --- |
| `APP_ENCRYPTION_KEY` | AES-256 key material for identity numbers |
| `TOKEN_PEPPER` | HMAC pepper for session/email token hashes |
| `PAYMENT_PROVIDER` | `sandbox` or `hepaid` |
| `KYC_PROVIDER` | `sandbox` or `dojah` |
| `EMAIL_PROVIDER` | `log` or `smtp` |
| `SESSION_TTL`, `VERIFY_TTL`, `RESET_TTL` | token lifetimes |
| `RATE_LIMIT_IP_PER_MIN`, `RATE_LIMIT_AUTH_PER_MIN` | abuse protection |
| `SCHEDULER_ENABLED`, `SCHEDULER_TICK` | transfer reconciliation + split retry |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | first-boot admin |

Secrets are never logged. Identity numbers are encrypted at rest and exposed only
as a last-four mask.

## Development

```sh
make test      # go test ./..., CGO disabled
make cover     # coverage summary
make lint      # gofmt check + go vet
make build     # bin/paysplit
```

Tests cover the automatic split path, failed-payout refunds, ledger balancing and
the auth/API envelope and gating.

## Deployment

```sh
docker compose up --build -d
```

The container runs as a non-root user, stores SQLite under a named volume, and
performs its own migrations. Use a single instance (or replace the in-process rate
limiter and job lock with Redis) when scaling horizontally. Terminate TLS at the
edge and point `BASE_URL`/`HEPAID_CALLBACK_URL` at the public host.

## Operational notes

- HePaid webhooks are verified with `t=<unix>,v1=<hex>` over `t + "." + body`
  using `HEPAID_WEBHOOK_SECRET`.
- Provider webhook events are persisted in `webhook_events` and processed once.
- Transfer retries reuse the original provider reference; reconciliation runs
  before any retry to avoid duplicate payouts.
- Admin pay-ins in sandbox auto-confirm; with HePaid they return a checkout URL
  and confirm through webhook or status polling.
- With Dojah selected, `/v1/kyc` calls the provider's liveness and selfie-to-ID
  checks; the local KYC simulator is not a substitute for provider verification.
- Receipts/statements are generated locally and are available only to the owning
  user.

## Project layout

```
cmd/api                 entrypoint, provider selection, scheduler, shutdown
internal/config         env loading, validation, safe defaults
internal/httpapi        router, middleware, handlers, admin/webhook surfaces
internal/service        auth, KYC, wallets, rules, split engine, ledger flows
internal/store          SQLite schema + repositories (users, money, ledger)
internal/provider/...   payment (HePaid/sandbox), KYC (Dojah/sandbox), email
internal/{money,ids,secret,pdf}  money math, IDs, crypto helpers, PDF writer
```

See `openapi.yaml` for the machine-readable API contract and `TOOL_CHOICES.md` for
the reasoning behind the stack.
