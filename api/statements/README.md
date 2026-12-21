# api/statements

Node (NestJS) thin gateway for receipts, bank-statement files and company
financial statements (system-design.md §4, S-1). It owns nothing: no
database, no Redis, no state between requests.

One route, behind `api.expendit.cuesoft.io/api/v1/uploads` (S-14):

```
POST /api/v1/uploads
Upload-Ticket: v1.<claims>.<signature>
Content-Type: multipart/form-data   (one part named "file")

202 {"id": "<job or statement id>", "kind": "import_job", "status": "processing"}
```

The flow (system-design.md §6.1):

1. `api/common` authorizes the upload (role, AI consent, rate limits,
   quota), creates the job or statement, and returns a short-lived signed
   ticket ([format](../common/contract/upload-ticket.md)).
2. This service verifies the ticket with `common`'s public key, with no
   call back, then checks the size before reading the body.
3. It checks the file type from its magic bytes, and downscales receipt
   images larger than 2048 px.
4. It writes the file to `<prefix>/tmp/<target id>/<ticket id>` in object
   storage, then publishes `upload.received` on the CueLABS shared bus's
   `cuelabs.uploads` lane, by pointer (system-design.md §16 I-18).

`api/common` takes it from there: it marks the ticket used, hands the job to
`api/analytics`, and deletes the file once it has been parsed (S-4).

| Status | Code | When |
| --- | --- | --- |
| 401 | `invalid_ticket` / `ticket_expired` | missing, forged, unknown key, or past `exp` |
| 413 | `file_too_large` | over the ticket's `max_bytes` (15 MB, S-6) |
| 415 | `unsupported_type` | magic bytes don't match the declared type |
| 503 | `storage_unavailable` / `queue_unavailable` | object storage or the bus (Kafka or Pub/Sub) down |

## Layout

The base every service shares, then this service's own modules:

```
src/main.ts            entry: JSON logs, CORS contract, error envelope
src/app.module.ts
src/config/            typed env config, fails fast on missing settings
src/health/            /health, /ready (bucket reachable; Kafka connected too when `BUS_DRIVER=kafka`)
src/bus/               `BUS_DRIVER` seam: producer interface, envelope + claim-check, Pub/Sub producer, topics
src/kafka/             Kafka (kafkajs) idempotent producer and the settle call to api/common
src/storage/           object store: gcs (cloud) | s3 (MinIO)
src/contract/          JSON Schema validation (schemas from api/common/contract)
src/telemetry/         JSON logger; the never-log list applies
src/errors/            ApiError + the envelope filter

src/ticket/            Ed25519 ticket verification
src/filetype/          magic-byte detection
src/upload/            the route, the ticket-first body reader, the hand-off
```

## Run

From the repo root, `make run-statements` copies `.env.example` to `.env` when it
is missing, installs the dependencies and starts the service; add
`UPLOAD_TICKET_PUBLIC_KEYS` from api/common first. `docker compose up statements` runs it with its
dependencies.

## Test

From the repo root: `make verify-statements` (typecheck, lint and tests).

The end-to-end spec boots the real Nest app with fake storage and a fake bus producer,
signs tickets with a throwaway key, and validates every published message
against the contract schemas.

The Pub/Sub producer spec runs against the emulator and is skipped unless
`PUBSUB_EMULATOR_HOST` is set (for example `localhost:8681`; the spec uses project `expendit-test`).
