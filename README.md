# Audit trail service

Beego v2 / Go 1.22 service. See [tracing handoff](docs/TRACING.md) for behavior,
compatibility notes, test results, remaining work, and the **unapplied** schema
proposal. Shared-module provenance and replacement instructions are in
[third_party/README.md](third_party/README.md).

## Run and logging

Build with Go 1.22+ and run with the repository as the working directory so Beego
finds `conf/app.conf`. The database must be reachable. No secrets are logged;
the existing checked-in database credential should be rotated and externalized
separately (not changed by this work).

```sh
go build -o audit-trail .
LOG_LEVEL=info ./audit-trail
```

Normal application logs are **JSON lines to stdout only**. `LOG_LEVEL` overrides
`loglevel` in `conf/app.conf` (`debug`, `info`, `warn`, `error`; default `info`).
One access record is always emitted even at warn/error application level.
`INCLUDE_REQUEST_ID_IN_LEGACY_BODY=true` enables additive IDs on legacy **object**
bodies only; default off. Always use the `X-Request-Id` response header as truth.

### pm2

Use pm2 to capture stdout; the service does not open or rotate a log file.

- Install rotation: `pm2 install pm2-logrotate`. Review retention/size settings for
  your audit traffic and observability retention requirements.
- **Do NOT enable `--time` or `log_date_format`**: adding timestamp prefixes breaks
  JSON lines. The JSON record already contains `time`. Do not use pm2 JSON
  wrapping (`log_type: "json"`) if your collector expects the service's JSON
  schema directly; it would nest/stringify the original record.
- Default pm2 locations are `$HOME/.pm2/logs/<app-name>-out.log` and
  `$HOME/.pm2/logs/<app-name>-error.log`; pm2 may add process/id suffixes, especially
  for instances. `PM2_HOME` changes the base; configured `out_file`/`error_file`
  override the locations. Inspect `pm2 describe <app-name>` for actual paths.
- Set pm2 `cwd` to this checkout/deployment root. Normal application logs go to
  stdout; stderr is reserved for fatal startup/runtime diagnostics.
- The removed service-owned destination was **`../logs/audit_trail.log`**, relative
  to process cwd. The only tracked reference was `main.go`. No deployment files,
  pm2 ecosystem files, scripts, or log-shipper configuration are in this repository.
  Check external deployment/collector configuration before relying on this change.

## Tests

```sh
go test ./...
go test -race ./...
go vet ./...
sha256sum -c third_party/gateway-go-common.sha256
```

The immutable upstream module has its own tests; `go test ./...` intentionally
respects the nested-module boundary. Running
`go test github.com/msys/go-common/trace` exposes a **pre-existing contradictory
upstream test**, documented in the handoff; the snapshot was not modified to
silence it.
