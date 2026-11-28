# Tracing implementation and handoff

## Request contract

Service name: `audit_trail_service`.

- Validate `X-Session-Id`, `X-Trace-Id`, `X-Request-Id` independently: exactly 8–64
  ASCII letters/digits/underscore/hyphen. No trimming, truncation, repair, or raw
  invalid-value logging. Repeated values for an ID header are discarded too.
- Missing/invalid request ID gets a UUID v4; missing/invalid trace ID gets that
  request ID; missing/invalid session stays empty. Health/direct calls still work.
- A Beego `BeforeRouter` filter stores IDs in `Request.Context()` and sets response
  `X-Request-Id` / `X-Trace-Id`. The outer Beego filter chain calls the SAME
  idempotent initializer first, covering static responses, pre-router failures,
  CORS preflight and early exits without generating IDs a second time.
- Trace headers are observability data only: never authentication, authorization,
  routing, primary keys, or idempotency keys. Nothing about business keying changed.
- Existing CORS options/allowlists/exposed-header lists are unchanged. The new
  headers are physically present, but browser JS cannot necessarily read them
  across origins until the gateway/CORS exposed-header policy allows it. Changing
  that policy requires separate approval.

## Logging and recovery

`internal/observability` adapts the immutable gateway trace module rather than
forking it. `third_party/README.md` records the exact upstream commit and replacement
steps; the four copied module files are unmodified.

All application logs are JSON stdout with `service`, `session_id`, `trace_id`,
`request_id`. Startup/framework/driver events have empty IDs because their APIs
have no request context. Request business logs are explicitly contextual. No
process-global "current request" variable is used (unsafe under concurrency).

- Removed all production `logs.*` call sites and model `fmt.Println` calls.
- Beego's logs adapter emits redacted structured events at corresponding severity,
  not raw arbitrary messages. It discards Beego's separate dev-mode access lines;
  `AccessLogs=false` disables its ordinary access logger. `runmode` remains unchanged.
- The standard library logger, ORM diagnostic logger, session logger, and MySQL
  driver logger also go through JSON/redaction adapters. SQL debugging is disabled.
  Raw third-party messages are NOT preserved because they can contain DSNs, query
  values, tokens, payloads, or user details; source/event/severity remain available.
- `internal/jsonoutput` provides an early, bounded-memory safety net for stray Go
  `fmt`/`os.Stdout` writes from dependencies: they become generic redacted JSON
  events. JSON handlers use the original stdout to avoid feedback. It flushes on
  normal shutdown; it does not intercept Go's test runner output or genuine
  runtime stderr. It is not a C/file-descriptor logging interceptor (no such
  dependency exists here). New dependencies need the same output review.
- Exactly one `access` line per request: method, URL path **without query**, matched
  route pattern when available (empty for pre-route/404), actual status, duration
  in milliseconds, actual written bytes, and IDs. These mandatory records bypass
  the application severity threshold. No IP/user agent, cookies, authorization,
  headers, request/response bodies or query values are included.
- Business events log only `audit_trail_id`, fixed operation/action type
  (`create`/`update`/`delete`), outcome, and tracing fields. Never serialize an audit
  row, action description, changed table/column, before/after values, or user model.
- Panics log IDs, outcome and frame locations. No raw panic value, stack argument
  values, local variables or source snippets. `runtime.CallersFrames` is used
  instead of `debug.Stack`, which can include argument values.
- An uncommitted panic returns HTTP 500 and
  `{"error":{"code":"internal_error","message":"internal server error","request_id":"..."}}`.
  No stack reaches clients. Beego `ErrAbort` remains an intentional early exit.
  **HTTP limitation:** if a handler has already committed/flushed a response, the
  server cannot replace its status/body. Log the panic and preserve the sent
  response; do not append an envelope. No buffering was added, to avoid changing
  legacy streaming/response behavior.

### Former file logging

Removed `logs.SetLogger(logs.AdapterFile, {"filename":"../logs/audit_trail.log"})`
from `main.go`. This was the **only tracked file-path reference** before the work;
there are no deployment/scripts/pm2/shipper files in this checkout. We cannot
inspect external infrastructure. Historical rotation came from Beego v2.3.4
adapter defaults, not explicit repo settings: rotate enabled, daily enabled,
7-day retention, 10,000,000 lines or 256 MiB size threshold (whichever triggers),
hourly disabled. There is no replacement application file writer or MultiWriter.
See the root README for pm2-logrotate, timestamp-prefix warnings and default paths.

## Legacy errors: deliberately unresolved, NOT normalized

`RespondError(status, code, message)` always includes the request ID and is used
only for new paths (currently panic recovery). Existing handlers still assign
and serve their existing objects, strings, arrays, nulls and status codes.
`LegacyBody` is a no-op unless `INCLUDE_REQUEST_ID_IN_LEGACY_BODY=true`.

| Path/condition | Existing wire response, preserved by default |
| --- | --- |
| POST `/v1/audit-trail/`, date/user/action/insert failure | HTTP 200; `AuditTrailResponseDTO` with `StatusCode: 308`, existing `StatusDesc`, existing audit object |
| POST success | HTTP 200; existing DTO (including its existing body `StatusCode: 308`) |
| GET `/:id` error | HTTP 200; DTO with `StatusCode: 608`, `Audit_trail: null`, existing `StatusDesc` |
| GET `/:id` success | HTTP 200; DTO with `StatusCode: 200`; existing `StatusDesc` is still `An error occurred` |
| GET `/`, malformed query pair | HTTP 200; `{}` from serializing a Go error |
| GET `/`, query/DB failure | HTTP 200; bare JSON error string (constructed DTO is overwritten) |
| GET `/`, success | HTTP 200; list/null (constructed DTO is overwritten) |
| PUT/DELETE | HTTP 200; `"OK"` or bare JSON error string |
| Unknown route / method / static / CORS | Existing Beego HTML/empty/body and statuses retained, plus the two trace response headers |

The sample Object controller is not registered by the active namespace; its body
handling also respects the flag without adding a route. With the flag enabled,
only JSON objects (including `{}`) receive additive top-level `request_id`.
Strings, arrays and null cannot receive a property without changing their type,
so remain unchanged even with the flag. Existing fields/codes/messages are not
rewritten. The response header is always the canonical request ID.

No app parser is present here. Inspection of the gateway found no audit-specific
parser; its tracing documentation warns that clients parse legacy body-level
`StatusCode`/`StatusDesc`. Do not normalize any of these shapes without client and
gateway sign-off. Raw legacy response error strings may contain DB details; this
work preserves them as required, but never logs them.

## Context and outbound I/O inventory

- All ORM helper functions in `models/{audit_trail,users,actions,roles}.go` now take
  `context.Context` and use operation-level `*WithCtx` methods (not the deprecated,
  ineffective `QueryTableWithCtx`). This covers all active audit CRUD plus
  user/action lookups and the unused auxiliary CRUD helpers.
- Writes use `models.WriteContext`, implemented with `context.WithoutCancel(ctx)`.
  IDs/other values survive; client cancellation AND client deadlines do not.
  Update/delete pre-read plus write use the same detached context. Reads outside
  write operations retain cancellable request context.
- There are **no explicit DB transactions** today. Any future transaction must
  derive the detached context BEFORE `BeginWithCtx`/`DoTxWithCtx`, and use it for
  the whole transaction. WithoutCancel has no deadline: DB/driver/server timeouts
  and a future service-owned write-time budget should be considered separately;
  no unapproved timeout/retry/idempotency policy was introduced.
- `main.go` previously registered its DB with v1 ORM while models used v2. It now
  registers with v2 and exits nonzero on startup failure. No ORM v1 imports remain.
- No production outbound HTTP/service calls, external cache, or queue publishers
  were found. `observability.Transport` is a tested forwarding helper for future
  HTTP clients: clone request, preserve context, remove stale IDs, apply the SAME
  three context IDs, never generate a downstream request ID. No synthetic call
  sites or retries were added.
- **No application queue consumers, schedulers, goroutines or background jobs that
  write audit rows were found.** The Object map is local sample data, not an
  external cache. Framework session GC (if enabled) does not write audit rows.
- Future producer/consumer work must explicitly carry the three IDs in message
  metadata, validate/restore them with shared context helpers, then use the
  detached write context. No existing message format needed changing.

### Remaining non-migrated logging/call sites

- Production first-party `logs.*` / `fmt.Print*`: **none**.
- Production external calls missing context: **none found**.
- Shared `trace.Recover`, `trace.AccessLog` and header-stripping helper remain
  unchanged upstream and are not used by this service. Their gateway-specific
  fields/policies are not appropriate here.
- Framework/driver internals remain third-party code, routed through safe JSON
  adapters; their context-free APIs cannot supply request IDs. Future request
  failures must also be logged from the contextual application call site.

## Schema proposal — NOT applied

Only service-owned main table: `audit_trail`. Related `users`, `actions`, `roles`
are reference/shared records, not observability migration targets here. No
transaction/payment/customer tables exist in this service's tracked schema.

Proposed, **not executable migration code / not run**:

```sql
ALTER TABLE audit_trail
  ADD COLUMN trace_id VARCHAR(64) NULL,
  ADD COLUMN request_id VARCHAR(64) NULL,
  ADD COLUMN session_id VARCHAR(64) NULL;
```

No indexes, backfill, keys, idempotency handling, model fields or write persistence
were added. New columns would be observability-only; historical rows stay NULL.
A separately approved model/write rollout would populate them, without changing
API serialization by accident.

### Capacity and locking review required before approval

We have **not connected to production**. Actual row count, size, MySQL/MariaDB
version and engine are unknown; the tracked migration declares no ENGINE. The
MySQL driver is not evidence of a specific server version or InnoDB table engine.
Ask the DBA for:

```sql
SELECT VERSION();
SHOW CREATE TABLE audit_trail;
SELECT ENGINE, TABLE_ROWS, DATA_LENGTH, INDEX_LENGTH
FROM information_schema.TABLES
WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'audit_trail';
```

`TABLE_ROWS` is approximate for InnoDB. Use the estimate first; an exact COUNT(*)
can scan a large table and should be scheduled/approved. Budget replica lag, free
space, write rate and table size for any rebuild; three populated IDs can add up
to 192 ASCII bytes per row plus length/null/row overhead (charset limits also
matter), though historical NULLs do not store full string payloads.

InnoDB on suitable MySQL 8.0 versions (instant ADD COLUMN introduced in 8.0.12)
may support this append-only nullable addition with ALGORITHM=INSTANT, subject to
actual version/table/row-format/instant-DDL limitations. **Even instant/online DDL
needs metadata locks** and can wait behind long transactions. Older MySQL,
MariaDB, unsupported InnoDB layouts or non-InnoDB engines can rebuild/copy the
table, consume substantial disk/I/O, and block writes/readers differently. Do not
assume MySQL/MariaDB online-DDL equivalence. Validate on a production-like copy,
choose an explicit supported algorithm (fail instead of silent copy fallback),
set a bounded metadata-lock wait, and schedule a rollback/maintenance plan.

## Validation and open questions

Verified using Go **1.22.10** installed outside the repository:

- `go test ./...`: PASS (header validation/injection/fallbacks, legacy bodies,
  panic/new-error response IDs, success/404/early/abort/CORS wire equivalence,
  one access record and byte/status accounting, outbound forwarding, sensitive
  data exclusion, severity handling, raw stdout redaction).
- `go test -race ./...`: PASS.
- `go vet ./...`: PASS.
- `go build`: PASS. Startup against unavailable local MySQL produced JSON-only
  stdout and no stderr, without exposing DSN/credentials. No live MySQL flow was
  exercised; a dependency-free test SQL driver verifies actual InsertWithCtx
  receives detached context and IDs, while reads still cancel.
- Snapshot checksum verification: PASS.
- `go test github.com/msys/go-common/trace`: **FAIL, pre-existing upstream test**
  `TestStripInternalHeaders_DirectFacing`. The same test first requires
  `X-Forwarded-Host` to be empty and then requires it to equal `r.Host`. The shared
  snapshot is intentionally unedited. That gateway-only stripping helper is NOT
  called here; please fix the contradictory test upstream and publish a reviewed
  module version. The remaining shared tests can be run independently.

Remaining decisions:

1. What are production table size/engine/server version, write-rate and DDL window?
2. What service-owned DB write timeout (independent of request deadlines) is safe?
3. When will the shared module be published and its contradictory test corrected?
4. Should the gateway/CORS expose the response IDs to browser JavaScript?
5. When can legacy raw errors/status/body quirks and the migration/schema mismatch
   (`DateChanged` exists in the model but not the tracked CREATE TABLE) be reviewed?
6. Verify external pm2/shipper configuration no longer expects the old log path.

## Illustrative JSON output

Creation (business ID becomes available, then the single access record):

```json
{"time":"2026-11-28T12:00:00Z","level":"INFO","msg":"audit write","service":"audit_trail_service","session_id":"session_123","trace_id":"trace_123","request_id":"request_123","audit_trail_id":42,"action_type":"create","outcome":"created"}
{"time":"2026-11-28T12:00:00Z","level":"INFO","msg":"access","service":"audit_trail_service","session_id":"session_123","trace_id":"trace_123","request_id":"request_123","method":"POST","path":"/v1/audit-trail/","route":"/v1/audit-trail/","status":200,"duration_ms":12,"bytes":420}
```

Panic (frame stack shortened here for readability; production includes frame
locations, not raw panic values or argument values):

```json
{"time":"2026-11-28T12:00:01Z","level":"ERROR","msg":"panic recovered","service":"audit_trail_service","session_id":"","trace_id":"trace_456","request_id":"request_456","outcome":"panic","stack":"audit_trail_service/controllers.(*Audit_trailController).GetOne /app/controllers/audit_trail.go:120\n"}
{"time":"2026-11-28T12:00:01Z","level":"INFO","msg":"access","service":"audit_trail_service","session_id":"","trace_id":"trace_456","request_id":"request_456","method":"GET","path":"/v1/audit-trail/42","route":"/v1/audit-trail/:id","status":500,"duration_ms":1,"bytes":111}
```

The sizes/durations/stack line numbers above are illustrative, not production
measurements. The stack's escaped newline remains inside one JSON log line.
