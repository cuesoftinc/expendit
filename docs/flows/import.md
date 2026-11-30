# Flow: Statement / Receipt Import

> The staged-review pipeline (architecture.md §4, system-design.md §6.1)
> from the user's side, with every edge case. **[Built 2026-10-05]**:
> create-then-upload with a ticket. `POST /api/v1/import` on api/common
> authorizes and returns an upload ticket, the file goes to api/statements
> (`POST /api/v1/uploads`), api/analytics decides, and api/common stores the
> result. Preconditions: authed; `ai_processing` consent for image imports,
> and for AI on PDFs (flows/auth.md §4).

## 1. Happy path

```mermaid
flowchart TD
    UP[/imports: drop file MI-2/] --> VAL{client checks}
    VAL -->|type/size fail| E0[inline error, no upload]
    VAL --> CREATE[POST /import → 201 job_id + upload_ticket]
    CREATE -->|403 consent · 413 · 415 · 429| E0
    CREATE --> SEND[POST /uploads with Upload-Ticket → 202]
    SEND --> POLL[GET /import/:jobId — processing]
    POLL --> DONE{completed?}
    DONE -->|failed| FAIL[job error state + guidance]
    DONE -->|completed| REVIEW[staged review table]
    REVIEW --> FIX[fix categories MI-4, un-flag false duplicates]
    FIX --> CONFIRM[confirm → ledger MI-3]
    REVIEW --> DISCARD[discard → job + staging purged]
```

## 2. Contracts per step

| Step | Contract |
| --- | --- |
| Client checks | CSV/XLSX/TXT/PDF/JPG/PNG/WEBP/HEIC; ≤ 15 MB **[Decided, S-6: the ticket carries the limit]**; images client-compressed ≤ 2048px, **server re-validates** (oversize → `413`; images over 2048px are downscaled by api/statements) |
| Create | `POST /import {file_name, size}` + `Idempotency-Key` (UUID per file selection). api/common checks role, `ai_processing` consent (images), the 10/hr and 30/day limits and the daily byte quota **before any bytes move**, then returns `201 {job_id, upload_ticket}`. The same key returns the same `job_id` **while the job is pending, processing or completed; a `failed` job releases its key**. Keys are stored in Postgres, so this holds across replicas. |
| Upload | `POST /uploads` (multipart `file`) with `Upload-Ticket`: a single-use, 5-minute Ed25519 ticket (S-5). The gateway checks the signature and size before reading the body, then the magic bytes against the declared type. It writes the file to `tmp/` and answers `202`. |
| Processing | api/analytics consumes `import.ready` (a pointer plus reference data) over Kafka. Job status goes `processing → completed \| failed`; poll every 2s with backoff, or SSE later. The UI shows the MI-2 AI-sparkle stage. The raw file is deleted once api/common stores the result (S-4). |
| Staged review | duplicates pre-flagged (`is_duplicate`) and excluded from the confirm count by default — user can re-include (false positives happen with recurring identical payments); AI categories carry the ✨ mark until touched |
| Confirm | `POST /import/:jobId/confirm` idempotent (second call → 200 no-op); writes ledger rows atomically — partial confirm is impossible: all-or-error. An **incomplete** job (a statement part could not be read) answers `409 import_incomplete` and writes nothing, unless the body carries `{"accept_incomplete": true}` |
| Discard | purges staging + job summary immediately |

## 3. Failure taxonomy **[Built 2026-10-05]**

| Code | Cause | UX |
| --- | --- | --- |
| `413 file_too_large` | > limit | inline, no upload |
| `415 unsupported_type` | magic-bytes check fails | "Upload a CSV, PDF, or receipt image" |
| `422 no_transactions_found` | parsed 0 rows (CSV headers unrecognized / PDF text empty / image not a receipt) | job completed-empty state: guidance per file type + "try a CSV export from your bank" |
| `422 password_protected_pdf` | encrypted PDF | "Remove the password and re-upload" |
| `503 ai_unavailable` | AI provider unavailable (Vertex in cloud, X-4; BYO Groq/Gemini self-host) and the file type needs AI (image; PDF after regex fallback fails) | "AI processing is temporarily unavailable" + retry later; CSV path unaffected |
| `403 consent_required` | `ai_processing` consent declined + file type needs AI (images always; PDFs proceed regex-only without AI, with a "reduced accuracy" banner) | consent sheet re-offer |
| `409 job_already_confirmed` | double confirm race | treat as success (idempotent) |
| `409 import_incomplete` | part of a statement read in parts could not be read (`incomplete: true`) | review banner names the missing parts; "Import N Anyway" stays disabled until the person ticks "I understand transactions are missing"; "Upload Again" offered |
| worker crash mid-job | job auto-marked `failed` by timeout reaper (10 min) | "Something went wrong — nothing was imported" + retry (new job) |

Partial AI extraction (some parts parse, some don't): a failed part is
retried once; if it still fails the job completes with `incomplete: true`,
`extraction: {parts_total, parts_failed, parts[{index, status}]}` and a
warning ("1 of 3 parts of this statement could not be read"). Every staged
row carries `source_part`. The review shows the banner and holds ordinary
confirmation (see Confirm above), never silent.

## 4. Duplicate semantics

- Detector compares staged rows against **ledger + other staged jobs** on
  (date ±1d, amount exact, same direction, normalized description similarity).
  Flagged rows are never dropped: two real same-day, same-value purchases both
  reach review, the later one flagged and re-includable.
- Re-uploading the same statement month → most rows flagged; confirm imports
  only the unflagged remainder — the "overlapping statements" case just works.
- Confirmed duplicates are the user's explicit choice (re-included manually).

## 5. Bank-sync convergence

Bank-synced batches (flows/bank-link.md) enter this same pipeline as jobs
with `source: bank_sync`; per-account **auto-confirm** (opt-in, after ≥3
manually-confirmed clean syncs **[Decided default]**) skips review for
duplicate-free jobs only — any anomaly or duplicate forces review.

## 6. Instrumentation & acceptance

Events: `upload_success{file_type}` (job completed), `import_confirmed`,
`import_discarded` — counters + file_type only (ECO-ANALYTICS constraint).

- [ ] Retry-storm on upload yields exactly one job
- [ ] Confirm is atomic + idempotent under double-click and race
- [ ] Every taxonomy row renders its distinct UX (fixture files per case)
- [ ] Statement re-upload imports only the non-duplicate remainder
- [ ] AI-down leaves CSV imports fully functional
- [ ] No transaction contents in logs (the `[pdf] sample:` class of leak, gone)

## 7. Anomaly rules registry **[Built 2026-10-05 in api/analytics `extract/anomaly/rules.py`, rule_version v1]**

The computational contract behind the anomaly vocabulary (data-model.md §1,
architecture.md §4.1) — rules-as-data like line-items.md §5, so a threshold
change is a docs PR, not a code change. Severity drives the AnomalyBadge
tint (design.md §3) and escalates `info → warn` when the flagging value
exceeds 2× its rule threshold.

| rule_id | Formula | Params (v1 constants) | Base severity |
| --- | --- | --- | --- |
| `large_transaction` | flag when `\|amount\| > max(k × median_90d, floor)` — median of trailing-90d confirmed transactions, same direction | `k = 5` · `floor = ₦50,000` | warn |
| `spending_spike` | category month total `> μ + z·σ` of the trailing window; rule skipped below the history minimum | `window = 6 months` · `z = 2` · `min history = 3 months` | warn |
| `abnormal_category` | flag when `\|amount\| > k ×` trailing mean of its category (same direction); rule skipped below the sample minimum | `k = 3` · `min = 5 prior transactions` | info |
| `duplicate_charge` | same normalized counterpart + exact amount within `N` days **post-confirm** — distinct from staged-import dedup (§4, which prevents re-imports); this catches double-billing already in the ledger | `N = 3 days` | warn |

Any anomaly on a bank-synced job forces review — §5's auto-confirm override
consumes these rules.
