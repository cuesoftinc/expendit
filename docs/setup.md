# Local Setup

## Prerequisites

- [Docker](https://www.docker.com/) and Docker Compose (the recommended path)
- For native development: [Go](https://go.dev/) 1.26+ (`api/common`),
  [Node.js](https://nodejs.org/) 24+ (`web`, `api/statements`),
  [Python](https://www.python.org/) 3.12+ (`api/analytics`)

## Configuration

Every service ships an `.env.example` with its native-run variables (names
per [system-design.md §10.3](system-design.md#103-environment-variables-names-only)).
Compose reads the root `.env`; never commit a real one.

```bash
cp .env.example .env
```

The root example already holds a **local-only** upload-ticket key pair, so
compose works as is. For anything else, generate a pair with
`make ticketkey KEY_ID=<kid>`.

## Quick start (Docker)

```bash
make up        # build + start the stack below
make logs      # follow logs
make down      # stop and remove
```

| Service    | URL                   | What                                                    |
| ---------- | --------------------- | ------------------------------------------------------- |
| web        | http://localhost:3000 | Next.js app on the real backend (sign in with Google)   |
| common     | http://localhost:8080 | API (`/health`, `/ready`, `/api/v1/*`)                  |
| statements | http://localhost:8081 | upload gateway (`POST /api/v1/uploads`)                 |
| analytics  | http://localhost:8082 | health only; works over Kafka                           |
| postgres   | localhost:5432        | app role `expendit_app` / `expendit_app`, db `expendit` |
| kafka      | localhost:9094        | topics created by `kafka-init`                          |
| seaweedfs  | http://localhost:8333 | S3-compatible object storage (`minioadmin` / `minioadmin`) |

A `jobs` container runs the sweeps (reaper, tmp-cleanup, retention) on a
loop. Cloud Scheduler calls them as `POST /internal/jobs/<name>` on `common`.

AI is optional locally. Set `GROQ_API_KEY` or `GEMINI_API_KEY` in `.env` to
enable AI categorization, PDF extraction and receipt images. Without one,
CSV and PDF (regex) imports still work.

## Running a service natively

Start the dependencies with `make deps-up`, then run each service from the repo
root. A service's `.env` (`.env.local` for the web) is copied from its
`.env.example` when it is missing.

```bash
# api/common, :8080 (migrations run at start)
make run-common

# api/statements, :8081
make run-statements

# api/analytics, :8082
make run-analytics

# web, :3000 against the real backend: Google sign-in, /api/v1
# proxied to common (:8080) and uploads to statements (:8081)
make run-web

# web in TEST_MODE: the in-app mock API, no backend needed
make run-web-mock
```

## Tests

`make verify` runs every row below.

| Service        | Command                                                                             |
| -------------- | ----------------------------------------------------------------------------------- |
| api/common     | `make verify-common` (`make test-common-short` skips the Postgres integration test) |
| api/statements | `make verify-statements`                                                            |
| api/analytics  | `make verify-analytics`                                                             |
| web            | `make verify-web`; e2e: `make test-web-e2e`                                         |

## Docs site

The docs in this folder are published with GitBook's Git Sync. Two files at
the repository root configure it: `gitbook-docs.yaml` names the site and
maps its space to the repository, and `.gitbook.yaml` points that space at
`docs/`, with `overview.md` as the first page and `SUMMARY.md` as the
navigation.
