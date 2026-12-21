# api/common

Go: the **CRUD owner** (system-design.md §4, S-1, S-2). It is the only
service that touches Postgres. It authenticates users (Google sign-in, X-1),
enforces the org-role matrix, owns every write, and stores the decisions
`api/analytics` makes exactly as made. It never decides anything about
financial data itself (S-7).

One image, two entry points:

| Binary | Runs | Where |
| --- | --- | --- |
| `server` | HTTP API, Kafka consumers, outbox publisher | Cloud Run service, min 0; settled over HTTP (system-design.md §16 I-16). Also serves `POST /internal/jobs/<name>` |
| `jobs <name>` | one sweep, then exits | by hand or compose; Cloud Scheduler uses the HTTP route (§6.7) |

## Layout

The base every service shares, then this service's own packages:

```
cmd/server/            entry: config → deps → migrate → seed → serve + consume + publish
cmd/jobs/              reaper | tmp-cleanup | retention | migrate | heartbeat (kafka, or pubsub with KAFKA_BROKERS)
cmd/ticketkey/         generates an upload-ticket key pair
internal/config/       typed env config, fails fast on missing settings
internal/bus/          topics, envelope + claim-check, contract validation, the per-message Router; drivers: Kafka (producer, consumers; default) and Pub/Sub (producer, push handler), chosen by BUS_DRIVER
internal/storage/      object store: gcs (cloud) | s3 (S3-compatible; SeaweedFS in compose)
contract/              JSON Schemas for every bus message (owned here; embedded)

internal/app/          wiring shared by the binaries
internal/auth/         Google OAuth client, session JWTs, one-time sign-in handoffs
internal/cache/        pending sign-ins and sign-in start limits (memory or Redis)
internal/middleware/   request id, logs, recovery, CORS contract, auth + org resolution
internal/router/       the HTTP surface (/api/v1, /internal/jobs, /health, /ready)
internal/handler/      thin handlers: decode → service → encode
internal/service/      CRUD rules, authorization, hand-offs to analytics
internal/repository/   all SQL; every query runs org-scoped under RLS
internal/model/        API shapes (mirrors web/src/models)
internal/ticket/       Ed25519 upload-ticket issuer (S-5)
internal/outbox/       transactional outbox publisher (§6.6)
internal/ratelimit/    Valkey fixed-window limits under `REDIS_KEY_PREFIX`; fails open (§9.2)
internal/sweep/        scheduled jobs (§6.7)
migrations/            forward-only SQL, applied at start under an advisory lock
```

## The HTTP surface

Paths follow the web contract (`web/src/models/repositories`) under `/api/v1`.
Every route needs the session: `Authorization: Bearer <session token>` or the
session cookie set by sign-in. `X-Org-Id`
picks the org; without it, the user's personal org is used. Another org's
id answers `404`, never `403` (engineering.md §2).

| Area | Routes |
| --- | --- |
| Sign-in (no session) | `GET /auth/sso/google?cv=` · `GET /auth/sso/google/callback` · `POST /auth/sso/exchange` · `POST /auth/logout` |
| Identity | `GET /me` · `GET,POST /orgs` · `PATCH /orgs/{id}` · `GET,POST /orgs/{id}/members` · `PATCH,DELETE /orgs/{id}/members/{userId}` · `GET,POST /consent` |
| Ledger | `GET,POST /categories` · `GET,PUT,DELETE /categories/{id}` · `POST /categories/{id}/merge,archive,unarchive` · `GET,POST /transactions` · `GET,PUT,DELETE /transactions/{id}` · `GET /report/monthly` · `GET /report/category` |
| Imports | `POST /import` → `{job_id, upload_ticket}` · `GET /import` · `GET,DELETE /import/{jobId}` · `POST /import/{jobId}/confirm` · `PUT /import/transactions/{id}/category,include` |
| Statements | `POST /statements` (upload → ticket, or manual line items) · `GET /statements` · `GET /statements/{id}` · `GET,PATCH /statements/{id}/mapping` · `POST /statements/{id}/confirm` |
| Computed | `GET /ratios?period=` · `POST /ratios/compute` · `GET,PUT /tax/profile` · `GET /tax/estimates` |

The file itself never comes here: `POST /import` and `POST /statements`
return a ticket, and the client sends the file to `api/statements`
(`POST /api/v1/uploads`). Ratios and tax estimates are computed by
`api/analytics`, so reads return the stored figures with
`"status": "current" | "recomputing"` and queue a recomputation when the
org's data changed since (§6.5).

## Scheduled jobs

Cloud Scheduler calls `POST /internal/jobs/{name}` (`reaper`, `tmp-cleanup`,
`retention`, `heartbeat`) with a Google OIDC token. The route checks that the
token's audience is `SCHEDULER_AUDIENCE` and that its verified `email` is
`SCHEDULER_INVOKER_EMAIL`, then runs the sweep inside the request. Answers:
200 `{"job","ms"}`, 401 no or bad token, 403 wrong email, 404 unknown name,
500 sweep failed, 503 either variable unset. `migrate` is not exposed.

## Kafka

| Consumes (topic: event) | Does |
| --- | --- |
| `cuelabs.uploads`: `upload.received` | marks the ticket used, job → `processing`, queues `import.ready` / `statement.ready` with reference data |
| `cuelabs.results`: `import.processed` | stores staged rows, summary and anomalies; deletes the raw file (S-4) |
| `cuelabs.results`: `statement.mapped` | stores line items and the v1 validation; deletes the raw file |
| `cuelabs.results`: `compute.results` | stores validation, ratio reports and tax estimates if computed from the current data version |

With `BUS_DRIVER=pubsub` (hosted on GCP, system-design.md §16 I-19) there are
no consumers, wake calls, settle drains or Aiven steps. Pub/Sub pushes each
message to `POST /internal/pubsub/uploads` or `/internal/pubsub/results`
(an ID token for `SCHEDULER_AUDIENCE` from an account in
`PUBSUB_PUSH_INVOKERS`); the handler runs the same per-message routine as the
Kafka consumer, publishes the outbox rows it queued, and answers 2xx whenever
Kafka would have committed. Topics are `<PUBSUB_TOPIC_PREFIX>-uploads|requests|results`
in `PUBSUB_PROJECT`. The reaper keeps its re-send, retention and tmp clean-up.

With `BUS_DRIVER=kafka` (the default; compose and Helm):
on Cloud Run (request-based CPU) a request publishes the outbox rows it
queued before the first byte of its response, then `internal/wake` sends
`POST /internal/settle` to the analytics pool that consumes them
(`WAKE_EXTRACT_URL`, `WAKE_COMPUTE_URL`, with a Cloud Run ID token) and waits
for it, and common reads the results it sent back. `POST /internal/settle` on
common itself drains the consumers, publishes the outbox and drains again; it
admits an ID token for `SCHEDULER_AUDIENCE` from the scheduler's account or
`SETTLE_INVOKERS` (statements calls it after each upload). The reaper settles
the pools while work is pending, then common's own consumers. Off Cloud Run
the publisher and consumers run on their own. Tax compute requests carry the
rule sets from `tax_ruleset`.

For the shared Aiven Kafka (system-design.md §16 I-17) the reaper also powers
Kafka back on through the Aiven API (`internal/aiven`, optional), sends a
heartbeat every 6 hours, and re-sends, once, the work of any import or
statement stuck in processing for 4 minutes (`service.ResendStuck`).

Everything it produces goes through the transactional outbox, so a message
is sent if and only if its write committed.

## Run

From the repo root, `make run-common` copies `.env.example` to `.env` when it is
missing, loads it and starts the server; `make ticketkey` generates the ticket
key. `docker compose up common` runs it with Postgres,
Kafka, Redis and SeaweedFS.

Use a **non-superuser** database role: superusers bypass row-level security.

## Test

From the repo root: `make verify-common`; `make test-common-short` skips the
Postgres integration test.

`internal/service` has an integration test that runs the import and
statement flows against a real Postgres as a non-superuser (so RLS is
enforced). It uses `TEST_DATABASE_URL` (a superuser URL; the test creates
its own role and database) or starts an embedded Postgres. `go test -short`
skips it.

## Not built yet

- Bank linking (Mono exchange, KMS-encrypted tokens, sync sweep, webhooks;
  migration phase C). The tables exist (`bank_link`, `provider_event`).
- Tax filings (`/tax/filings`, TAX-002), reports and downloads
  (`/reports`), and data rights (`/account/export`, `/account/purge`). Tables
  exist; routes come with their phases.
- OpenTelemetry export (X-9): logs are JSON on stdout today.
