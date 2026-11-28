# Immutable gateway shared tracing module

`gateway-go-common/` is a **byte-identical source snapshot, do not edit locally**.

- Source repository: https://github.com/7erminal/msys_mobilization_gateway
- Gateway commit: `a79a370ee178066e3f5a163ce69f0813cb6b249c`
- Source directory: `go-common/`
- Declared module: `github.com/msys/go-common`, Go 1.22
- Gateway requires `v0.1.0` with a local replacement; this is **not a verified
  published v0.1.0 release**. The commit above, not a tag, is the source pin.
- Snapshot includes all four source-module files, including its original README
  and tests. No generated go.sum or service-specific changes belong there.
- Checksums: `gateway-go-common.sha256` (paths relative to repository root).

Verify locally from the repository root:

```sh
sha256sum -c third_party/gateway-go-common.sha256
go test github.com/msys/go-common/trace
```

To compare to the pin directly, fetch the gateway at the commit above and compare
its `go-common/` directory with this snapshot using `diff -r`. Do not compare to
moving HEAD. Updates require a reviewed new upstream commit, a full fresh snapshot,
updated pin/checksums, and rerunning both service and shared-module tests.

## Replace with the published module

1. Publish/access a reviewed release of `github.com/msys/go-common` containing the
   approved trace contract. Confirm its correspondence to this pin; do not assume
   a future `v0.1.0` tag has the same content.
2. Configure private-module GitHub access through your normal build credentials
   and `GOPRIVATE=github.com/msys/go-common` if necessary.
3. From the repository root, run:
   ```sh
   go mod edit -dropreplace=github.com/msys/go-common
   go get github.com/msys/go-common@<reviewed-release>
   go mod tidy
   go test ./...
   go test github.com/msys/go-common/trace
   ```
4. Imports already use the real module path; no application import edits are
   needed. Remove the snapshot, this checksum file, and this provenance note only
   after the normal build/test pipeline resolves the released dependency.

All service-specific policy lives in `internal/observability/`: the shared
`Recover` helper is deliberately NOT called (it logs raw panic values and uses a
nonmatching error code); gateway access-log fields not appropriate here are also
not used. Shared validation, UUIDs, context, header application, contextual logger,
and standard error-envelope construction are used unchanged.
