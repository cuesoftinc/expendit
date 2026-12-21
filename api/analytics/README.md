# api/analytics

Python (FastAPI) processing service: **every decision** in Expendit
(system-design.md §4, S-7). It has no database and no public ingress. Work
arrives over the message bus (Kafka, or Pub/Sub on GCP) with the reference data it needs, and results go back to
`api/common`, which stores them exactly as computed. Files are read from the
temporary object store (`tmp/`) that `api/statements` wrote to (S-2, S-3).

Two worker pools from one image (D8), selected by `ANALYTICS_POOL`:

| Pool | Consumes (topic: events) | Produces | Work |
| --- | --- | --- | --- |
| `extract` | `cuelabs.requests`: `import.ready`, `statement.ready` | `cuelabs.results`: `import.processed`, `statement.mapped` | parse CSV/XLSX/PDF/images, duplicates, categories, anomalies, import summary + narrative, statement row mapping |
| `compute` | `cuelabs.requests`: `compute.requested` (tax requests carry their rule sets), `system.heartbeat` (dropped) | `cuelabs.results`: `compute.results` | statement derivations + validation, ratios, PIT/CIT/VAT estimates and filing figures, dashboard summary |

The lanes belong to the CueLABS shared bus (system-design.md §16 I-18):
a pool skips every message that isn't an Expendit event it handles, and
sends every payload by pointer. In cloud both pools scale to zero on request-based CPU: api/common calls
`POST /internal/settle` on a pool after publishing for it, and the pool
handles everything waiting (within 25 s) before it answers, so its results are
in Kafka when common reads them (system-design.md §16 I-16). The route checks
a Google ID token for `INTERNAL_AUDIENCE` from `INTERNAL_INVOKERS` and answers
503 when they are unset.

`BUS_DRIVER` picks the bus (default `kafka`; an unknown value fails at startup).
On `pubsub` (GCP) there is no consumer and nothing to drain: a push
subscription per pool (extract: `import.ready` and `statement.ready`; compute:
`compute.requested`; the filters are on the `type` attribute) posts each message
to `POST /internal/pubsub`, the pool handles it inside that request, and the
answer is the acknowledgement (204 whenever Kafka would have committed, 5xx only
when the work was cancelled mid-message). Results go to the `<PUBSUB_TOPIC_PREFIX>-results`
topic (default `expendit-results`) with attributes `type`, `request_id`,
`schema_version` and `product`. The route accepts a Google ID token for
`INTERNAL_AUDIENCE` from `PUBSUB_PUSH_INVOKERS`. `POST /internal/settle`
answers 204 and does nothing on `pubsub`; the heartbeat is not handled.
Both drivers run the same per-message routine (`kafka/dispatch.py`).

`all` runs both in one process (compose, Helm).

## Layout

The base every service shares, then this service's own packages:

```
app/main.py            entry: lifespan wires config → storage → Kafka → pools
app/config.py          typed env config, fails fast on missing settings
health/                /health, /ready (ready = every consumer running; on pubsub, the publisher is up)
kafka/                 topics, envelope + claim-check, producer, consumer, dispatch (shared per-message routine), pubsub (publisher)
storage/               object store: gcs (cloud) | s3 (MinIO)
contract/              JSON Schema validation (schemas from api/common/contract)
telemetry/             JSON logs; the never-log list applies

extract/               the extract pool
  pipeline.py          import.ready → import.processed
  parse/               CSV/XLSX, PDF regex fallback, image MIME
  dedup/               flows/import.md §4 duplicate rule
  categorize/          keyword rules, then AI
  anomaly/             flows/import.md §7 rules registry
  summary/             totals + AI narrative
  mapping/             statement rows → canonical keys (statement.ready)
  ai/                  Vertex (ADC) | Groq | Gemini
compute/               the compute pool
  handler.py           compute.requested → compute.results
  registry/            line-item vocabulary + ratio registry (line-items.md)
  derive/              statement derivations + identity checks
  ratios/              the 22 metrics with traces and bands
  tax/                 rule sets (from Kafka), PIT/CIT/VAT, authorities
  summary/             dashboard AI summary
tests/
```

## Run

From the repo root, `make run-analytics UVICORN_ARGS=--reload` copies
`.env.example` (which points at the compose Kafka and MinIO) to `.env` when it is
missing, installs the requirements and starts the service. `docker compose up analytics` runs it with its
dependencies.

## Config

See [.env.example](.env.example). Required: `KAFKA_BROKERS` (only with
`BUS_DRIVER=kafka`), `PUBSUB_PROJECT` or `GOOGLE_CLOUD_PROJECT` (only with
`BUS_DRIVER=pubsub`), `STORAGE_BUCKET`, `STORAGE_PREFIX`. AI is optional: with no provider set,
CSV and PDF imports still work (PDFs through the regex parser), and image
imports fail with `ai_unavailable`. AI runs only when the message says
`ai_allowed` (the user's `ai_processing` consent, E-3).

## Test

From the repo root: `make verify-analytics` (installs the test requirements, then
pytest and ruff).

The Pub/Sub publisher test runs against an emulator: set `PUBSUB_EMULATOR_HOST`
(for example `localhost:8681`; project `expendit-test`). It is skipped when unset.

Tests validate every message they produce against the schemas in
`api/common/contract` (`CONTRACT_DIR` overrides the location).

## Not built yet

- PDF and image **statements** (company financials) need AI table
  extraction; they fail with `ai_unavailable` until it lands. CSV and XLSX
  statements work.
- Runway from cash-flow statements (when 3+ confirmed cash-flow periods
  exist) returns n/a; the ledger-burn path works.
- Every tax rule set ships **unsigned** (`estimate_only`), so filing figures
  are refused with `ruleset_unsigned` until a licensed practitioner signs
  them off (tax-engine.md).
