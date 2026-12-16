# Changelog

All notable changes to Expendit are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Weekly Dependabot coverage for GitHub Actions, service Dockerfiles, and root Docker Compose images (#534).
- `gitbook-docs.yaml` for GitBook's site-wide Git Sync, and `web/.gitignore` ignores the `AGENTS.md` that `next dev` writes (#528).
- `POST /internal/jobs/<name>` on api/common, guarded by scheduler OIDC token.
- Rate limiter keys carry the `REDIS_KEY_PREFIX` product prefix.
- Staging estate documented: Cloud Run, Cloud Scheduler, managed Kafka and the `stg` secrets config.
- **Release workflow and deploy runbook.** `.github/workflows/release.yml`
  builds the three API images on every merge to main and points the Cloud Run
  services at the new digests via WIF in the `Sandbox`
  environment, failing unless every revision is Ready.
  `docs/deploy-runbook.md` is the operator's checklist for GCP, Firebase
  Auth, managed Postgres, Kafka (topics and ACLs) and Redis, IAM and the
  website switch-over.
- **The ratified system design, built (S-1…S-14, 2026-10-05).** Three
  services on one base layout: `api/common` (Go, the only Postgres client,
  with row-level security, Firebase auth, upload tickets, a transactional
  outbox and sweeps), `api/statements` (Node, a stateless ticketed upload
  gateway) and `api/analytics` (Python, every decision, in extract and
  compute worker pools). JSON Schemas for all eight Kafka topics live in
  `api/common/contract/` and are validated by every service. The compute
  pool now runs statement validation, the 22 ratio metrics and PIT/CIT/VAT
  (including the legacy regimes) from rule sets delivered as data.
  docs/system-design.md, docs/decisions.md.

- Datadog service catalog entry for the Expendit system.
- Mock reset endpoint `POST /api/mock/v1/testing/reset` (reseeds the
  in-memory store to seed state), matching the sibling repos' e2e
  test-harness convention (#268).
- Web app manifest at `/manifest.webmanifest`: product identity, token
  colors and the brand icons; the SEO spec now locks it (#262).
- Settings goes route-backed tabs: Organization | Members | Data & privacy |
  Notifications, each deep-linkable (#240).
- Categories gains an Archive tab: routed Active | Archive registry views
  (#245).
- Self-host install snippet goes tabbed: Docker Compose and Helm (#239).
- Real date pickers: `DatePicker`/`MonthPicker` grids, and `PeriodPicker` goes
  pick-or-type (#235).
- SEO plumbing: sitemap, `robots.txt`, canonical URLs, and a 1200×630 Open
  Graph card (#253).

- Full web implementation: the dashboard application (expense/income tracking,
  reports, bank statement import and mapping review, categories, settings)
  rebuilt from the shared component registry over a mock CRUD API, and the
  marketing home page rebuilt to match, backed by a realistic seven-month
  seeded ledger.
- Interactive Scalar API reference at `/docs/api`, rendered live from the
  repository's OpenAPI spec.
- Tri-state theme control (light / dark / system).

- Production service bootstrap: `/health` + `/ready`, structured `slog` logging,
  `RequestID`/`Logger`/`Recovery`/CORS middleware, and graceful shutdown.
- Local Docker stack: root `docker-compose.yml` (mongo, redis, api-common:8080,
  web:3000), compose-driven `Makefile`, and `.env.example`.
- Standardized repository structure and shared CueLABS™ community-health files
  (SECURITY, CODE_OF_CONDUCT, CONTRIBUTING, CODEOWNERS, PR/issue templates), a
  scoped Dependabot config, `deploy/{docker,helm,terraform}`, and
  `docs/overview.md` + `docs/setup.md`.
- Optional `envFrom` secret hook in the Helm deployment template so real
  deployments can inject `JWT_SECRET`/SMTP credentials from Kubernetes Secrets.

- `.cuelabs/project.yaml` — the CueLABS project manifest (standards
  catalog v2): declares surface truth — web active; `api/common` and mobile flutter planned —
  so standards tooling audits declared state instead of inferring it (#274).

### Changed

- `NEXT_PUBLIC_TEST_MODE` is switched on with `true` instead of `1`.
- Docs describe provisioning without naming internal repositories.
- `api/intake` → `api/statements`, `api/process` → `api/analytics` (S-1).
  Uploads are create-then-upload: `POST /api/v1/import` (or
  `/statements`) returns an upload ticket, and the file goes to
  `POST /api/v1/uploads`. The cap is 15 MB, carried in the ticket. Files
  travel by pointer through temporary storage instead of base64 in Kafka,
  and are deleted once parsed (S-3, S-4, amending E-5).
- Compose runs Postgres, Kafka (KRaft), Redis, MinIO and the Firebase auth
  emulator; the Helm chart adds the sweeps as CronJobs and API ingress
  routing; CI tests all three services.

- Web eslint wires `eslint-plugin-testing-library` (flat/react preset)
  over the co-located tests — it was declared as a dev dep but never
  configured. `no-container`/`no-node-access` stay off (the
  component-reuse policy builds visual components bespoke from the token
  layer, so their tests assert non-semantic structure by design); the
  genuine findings it surfaced are fixed (`renderHook` results
  destructured in `use-saved-views.test.ts`, an empty-callback `act()`
  around a clipboard-promise flush replaced with a real fake-timer
  advance in `CodeSnippet.test.tsx`) (#271).
- Parity wave: mock server routes move under the versioned
  `/api/mock/v1/*` path (client base path, tests, e2e fixtures, and docs
  updated to match); `src/mocks/db.ts` renames to `store.ts`;
  `config/env.ts` converges on the shared `env` object shape
  (`env.apiBase`/`env.testMode`) instead of `isTestMode()`/`apiBase()`
  functions; Node 24 + Go 1.26 toolchain alignment (CI `node-version`, a
  new `web/.nvmrc`, `api/common`'s `go.mod`/Dockerfile, and a Dependabot
  major-version ignore block) with matching `web/package.json` bumps
  (Next 16.2.11, React/React DOM 19.2.8, jest-dom v7, `@types/node` ^24,
  and others); the dev-tools indicator repositions to bottom-right instead
  of being disabled; and the root README + `.env.example` files converge
  on the shared CueLABS™ template (prose overview, plain-indent repo tree,
  `make`-target quick start, `── section ──` headers, license/build
  badges) (#268).
- Dashboard rail prefetch is intent-based: a pillar's chunks load on the
  first hover/focus of its nav item instead of on viewport entry, so a cold
  dashboard route ships only its own chunk set (~204K vs ~355K settled JS
  on accounts) with navigation latency unchanged (#262).
- The skip link converges on the canonical construction
  ("Skip to content") (#262).
- Mock-data module renamed `src/mock/` → `src/mocks/` for tree-shape parity
  with the sibling repos (#256).
- `/docs/api`'s Scalar reference now loads on user intent instead of shipping
  eagerly with the route; a dashboard bundle audit found every route's
  shared weight is the framework + prefetch floor, with nothing safe to cut
  (#257).

- Chart fidelity: `Chart`/`Line` y-axis tick labels and gridlines now match
  the Figma master; the cash-flow line no longer renders dashed under fill
  mode; the fill-mode plot no longer slides under the y-axis labels (#228,
  #229, #243, #244).
- Destructive actions (row delete, ledger closeout) now use the quiet-danger
  button styling instead of a loud red (#246, #250).
- Dead-code and env-plumbing cleanup: removed dead symbols, an orphaned
  asset/fixture, an unused popover dependency, and the dead
  `NEXT_PUBLIC_GOOGLE_CLIENT_ID`/`NEXT_PUBLIC_BASE_URL` env plumbing; piped
  Playwright's `webServer` output so CI server deaths are diagnosable (#247,
  #248, #249).

- Mobile-responsive pass: no document-level side-scroll at 390px on the home
  page or any dashboard route; wide data surfaces (ledger, staged review,
  statement grid, mapping review) now scroll within their own containers.
- Cash-flow and report charts start at ledger onset instead of zero-filling
  months before an organization's first transaction; fiscal-year trend
  markers are discrete.
- Dependency and tooling cleanup: retired the MUI/Emotion UI kit, Axios, and
  other dead runtime dependencies; migrated to `date-fns`; retired Jest in
  favor of co-located Vitest; adopted Tailwind v4 and a typed Next.js config;
  cross-repo tooling parity (shared boundary gate, canonical lint/format/test
  configs) with the other CueLABS™ repositories.

- Canonical Go module path `github.com/cuesoftinc/expendit/api/common`; SMTP_*
  env vars upper-cased; web components renamed to PascalCase files with
  kebab-case routes (`/forgot-password`); eslint flat config; jest wired with
  passing tests; standard-form Helm chart + cluster-agnostic terraform;
  per-service internals standardized.
- Migrated `api/common` to `cmd/server` + `internal/` with singular
  purpose-based packages and `snake_case.go` files.
- Standardized web naming (kebab-case folders + modules, PascalCase components);
  moved `src/API/APIS` → `src/api`.
- Aligned README + docs (overview, setup) to the shared CueLABS™ section
  structure; run commands use `make up` / `go run ./cmd/server`.
- Rewrote README/CONTRIBUTING to match the real stack (Go + Gin + MongoDB,
  Next.js); aligned `.gitignore`, `.editorconfig`, and `.dockerignore` to the
  shared standard.
- Fixed the Makefile to use Go tooling (it previously invoked npm against the Go
  service) and corrected CODEOWNERS.
- Helm values now document the external MongoDB/Redis requirement (the chart
  does not deploy databases); `web/.gitignore` + `web/.env.example` aligned to
  the shared standard; `income.go` renamed to `income_model.go`.

- `SECURITY.md` and `CONTRIBUTING.md` synced to the v2 standards
  templates: the security policy gains the private-vulnerability-reporting
  flow with the dedicated `security@cuesoft.io` mailbox, and contributor
  setup routes through the README, `.env.example`, and `make help` (#274).

### Removed

- MongoDB, `JWT_SECRET` and the password/JWT auth routes, the gateway's
  in-memory idempotency cache, and the trusted-proxy client-IP settings
  (rate limits are per org now).

- The legacy MUI-era dashboard and marketing app, and the redirect stubs for
  its old routes (which now 404).

- Dead gRPC surface (unwired Go proto/interceptor and the web grpc-methods/
  proto chain whose deps were never installed), dead util/model files, stale
  api Makefile, orphan template/marketing assets, debug console/print logging.
- Dead `configs` package, a broken gRPC `main_test.go`, and stray
  `k8s/deployment.yaml` manifests.
- GitHub Actions CI workflow and a committed `api/common/main.exe` build artifact.
- Dead `GenerateUniqueToken` util (and its `randstr` dependency), the leftover
  `X-UserID` CORS allow-header, and commented-out gRPC remnants in the web
  sign-in/sign-up hooks.

### Fixed

- The database owner migration test runs on the CI Postgres service instead of downloading an embedded server from Maven Central, which failed the main push build once.
- Release deploys also retry while the region is out of CPU quota.
- The database moves to the role the service connects as when Postgres allows it.
- Partial statement imports are marked incomplete and need explicit acceptance to confirm.
- Statement imports log categorization counts, never descriptions, and keep keyword categories when the AI call fails.
- Deploys retry image pull errors for 45 minutes instead of 20.
- Outbox publishes before responses and consumers drain through `POST /internal/settle`.
- Release deploys retry while Cloud Run cannot pull a fresh image.
- Root metadata carries the brand positioning instead of placeholder copy:
  `layout.tsx`'s title now matches the home og/twitter card
  ("Expendit — See every naira. File every tax."), its `description` and
  the web manifest's drop the leftover "Expense tracker App" for the
  ratified tagline, and the home page's og:description and
  twitter:description (previously two different strings) now share one
  constant (#272).
- Docs currency pass: `web/README.md`'s test command and app-area list now
  match the shipped app (Vitest/Playwright, not retired Jest); the
  `web/src/legacy/` and `mobile/` claims in `web-implementation.md` describe
  the standing guardrail without asserting trees that aren't there yet;
  `pages.md`'s A1 nav copy matches `MarketingNav`/`HomeView`; `roadmap.md`'s
  Phase 3 collapses into the ratified Mono/Firebase state (no longer
  blocked by D1); `api.md` documents `GET /ai/summary/:userID`;
  `flows/auth.md` future-tenses the credential-system retirement;
  `design.md` drops stale rename parentheticals (#267).

- Session-restore gate hardening (flows/auth.md §2, ratified 2026-07-22):
  `/signin` gains the reverse guard, a signed-in visitor is replaced to
  `/dashboard` and never sees the CTA, and a failed session read now reads
  as signed out instead of stranding the auth guards at their loading
  state; the provider contract (return `null`, never throw) is documented
  on `AuthProvider.currentUser()`, and the e2e cold-start pair locks both
  directions (#266).
- Demo embeds highlight the surface they depict in the nav rail (Overview /
  Imports / Tax center) instead of always marking Overview active — canvas
  parity for the hero and walkthrough thumbs (#265).

- Ratio gauges format the period delta (2dp ratio convention, or the
  metric's own style — days stay integer) instead of printing the raw
  float (#262).
- Accessibility closeout: valid tab IDREFs in code snippets, date-picker
  popover focus containment, named table headers, a skip-to-content link,
  distinct nav landmark labels, and deferred below-the-fold demo panels
  cutting home mobile blocking time; overview layout shift drops to ~0
  (#260).
- Contrast-token canon: AA-compliant `-text` variants for the tinted-chip
  recipe so tinted text clears 4.5:1 in both themes (#254).
- Signin's legal links now point at the canonical Cuesoft policies, and the
  onboarding AI-consent sheet's "privacy hub" mention is now a real link
  (#258).

- Figma↔code convergence pass: settings uniques, Wordmark parity, full-ledger
  explain comparables, `Select` `aria-label` wiring, how-it-works thumbnail
  sizing, landing typography, and the `DatePicker` popover placement/
  modal-safe merge `Select`/mid-band balance (#230, #232, #233, #238, #241,
  #242).
- Accessibility: checkboxes now carry accessible names (axe critical errors
  ×60 → 0) and overlays restore focus to their trigger on close (#252).

- An unset theme preference now boots the design default instead of forcing
  a theme choice; the `/docs/api` header now coexists cleanly with the rest
  of the app shell.
- Floating-layer viewport collision clamping; demo-realism and usability QA
  passes across the app.

- Change-password verified against the wrong argument order (always failed);
  reset-password email linked a 404 path; request-path `log.Fatal`/`log.Panic`
  could kill the server; JWT/SMTP env read at call time (empty-key signing).
- Malformed `validate` struct tags on the expense/income category models meant
  those validations were silently skipped; the forgot-password form stayed stuck
  in a loading state after early validation errors; per-request contexts leaked
  in several user handlers (`defer cancel()` is now immediate); stale
  `expendit-server` module references in README/docs.

### Security

- Rate limiting is no longer bypassable by varying `X-Forwarded-For`.
  `gin.New()` trusts every proxy, so `c.ClientIP()` returned the caller's own
  leftmost forwarded entry and a fresh header meant a fresh bucket. The engine
  now sets no trusted proxies, and `internal/clientip` attributes requests
  against verified proxy CIDRs (`TRUST_PROXY_HEADERS`, `TRUSTED_PROXY_CIDRS`,
  `TRUSTED_PROXY_HOPS`, `CLOUDFLARE_PROXY_CIDRS` — the shared trusted-proxy contract),
  falling back to the network peer when the chain cannot be trusted. CIDRs
  rather than a hop count because Cloud Run ingress is open: the
  direct-to-origin chain is one hop shorter than the Cloudflare one.
- Removed the `X-UserID` header-trust middleware (IDOR) — identity comes only
  from the JWT `uid` claim; `UpdateUser` no longer accepts `user_type` from the
  request body (self privilege-escalation); expense reads now require auth.
- Migrated auth from the abandoned `dgrijalva/jwt-go` to `golang-jwt/jwt/v4` and
  added JWT signing-method validation.
- Bumped `golang.org/x/crypto` (critical advisories) and `excelize`; applied
  non-breaking npm fixes and pinned `postcss`.
- Password reset tokens are no longer written to server logs; `password` and
  `refresh_token` are excluded from all JSON API responses; `util.ParseToken`
  rejects non-HMAC signing methods.
