# Code that does not follow the Go guide yet

This file lists where ledgerly's Go code departs from [go-guide.md](go-guide.md). It is the work list for bringing the old code in line. Each group is sized to become one issue and one pull request.

Measured on 2026-12-28 at commit `bb1c872`. Counts cover both modules unless a row says otherwise. Delete a group when its work merges, and delete this file when the last group is gone.

**Limits for every conversion:** no hashed field, hash order or tenant check changes. Behaviour stays the same, and the tests that pass before the change pass after it.

## Suggested order

A later group is easier when an earlier one is done.

1. Lint findings (group 12). It is small, and it lets `make lint` report every line.
2. Tests: groups 1 to 4. Tests through the public API make every later change safe to check.
3. Construction and dependencies: groups 5 to 9.
4. Errors: groups 10 and 11.
5. Documentation: group 13.

## Tests

### 1. Test files in the package under test (guide 8.3)

17 of 38 test files declare the package they test.

| Where | Files |
|---|---|
| `sdk/go` | 9: `counter_test.go`, `coverage_extra_test.go`, `delivery_test.go`, `handler_test.go`, `matcher_conformance_test.go`, `poller_test.go`, `record_test.go`, `seq_test.go`, `transport_test.go` |
| `internal/cli` | 6: `events_post_test.go`, `export_test.go`, `root_test.go`, `testhelpers_test.go`, `token_test.go`, `verify_test.go` |
| `api/http` | 1: `subject_internal_test.go` |
| `internal/storage/postgres` | 1: `lockkeys_internal_test.go` |

`internal/cli/export_test.go` tests the export command. Section 8.3 of the guide gives that file name another meaning, so the file needs a new name.

### 2. Assertions written by hand (guide 8.4)

No test uses testify. There are 597 calls to `t.Errorf`, `t.Fatalf`, `t.Fatal` or `t.Error` across the 38 test files. testify is already in the root `go.mod` as an indirect dependency. `sdk/go` has no dependencies today and gains this one for tests only.

### 3. Test names and grouping (guide 8.5)

126 of 168 test functions have an underscore in their name, such as `TestFetchBlock_OtherTenant_NotFound` (`internal/storage/postgres/postgres_test.go:85`). Only 10 calls to `t.Run` exist.

### 4. No shared storage suite (guide 8.6)

`internal/storage/memory/memory_test.go` and `internal/storage/postgres/postgres_test.go` test the same interface with different cases. The memory tests have no case for another tenant's block. The same holds for the two `rules_test.go` files.

## Construction and dependencies

### 5. Panics and setup in `init` (guide 2.2, 2.3)

| Where | What |
|---|---|
| `service/service.go:27` | `init` builds the logger |
| `service/service.go:34` | `panic` when the logger cannot be built |
| `cmd/ledgerly/main.go:15` | `panic` when the service fails to start |

### 6. Constructors and type names (guide 2.1, 3.1, 3.2)

| Where | What |
|---|---|
| `api/http/http.go:14` | The server type is named `T` |
| `service/service.go:60` | The service type is named `T` |
| `api/http/http.go` | `New(ctx, stor, ruleStore, cfg, log)` takes five arguments, returns no error, and needs `DefaultConfig()` for its defaults |
| `service/service.go:56` | `New()` takes no config. The port `:8080` and the dev-mode token setting are fixed in `Run` |

### 7. The logger (guide 4.1)

The server uses zap in five files: `service/service.go`, `api/http/http.go`, `api/http/auth.go`, `api/http/logger.go` and `internal/audit/worker.go`. The logger in `service` is a package-level variable. The SDK already uses slog.

### 8. The clock (guide 4.2, 8.7)

Seven direct calls to `time.Now()` outside tests.

| Where | Used for |
|---|---|
| `internal/audit/events.go:23` | `OccurredAt` of a new event, which is hashed |
| `api/http/rules.go:116`, `api/http/rules.go:202` | Rule timestamps |
| `api/http/logger.go:39` | Request duration |
| `sdk/go/handler.go:221`, `sdk/go/handler.go:432`, `sdk/go/handler.go:457` | Start time, `OccurredAt` and log records in the SDK |

Tiger also reports 4 places where a call runs for each entry of a map in an order that changes from run to run (TS-T02), for example `internal/audit/worker.go:141`.

### 9. Goroutines (guide 6.1, 6.2)

Six bare `go` statements outside tests, and no package has a leak check.

| Where | Owner today |
|---|---|
| `cmd/ledgerly/main.go:32` | None |
| `service/service.go:106` | None |
| `internal/audit/worker.go:67` | A `WaitGroup`, with `Add(1)` by hand |
| `sdk/go/handler.go:268` | Not checked |
| `sdk/go/poller.go:94` | Not checked |
| `sdk/go/seq.go:184` | Not checked |

## Errors

### 10. Error wraps (guide 5.1, 5.2)

151 calls to `fmt.Errorf` outside tests. None uses the `during X(): %w` form. Tiger reports 27 places that add text to an error from ledgerly's own module (TS-E09), for example `api/http/rules.go:269`. It also reports 72 places that drop an error with `_` (TS-E02), most of them in tests.

### 11. Client errors (guide 5.3)

32 calls to `http.Error` in `api/http` choose a status and a text in place. `api/http/handlers.go:52` sends `err.Error()` to the client. This is the `api/http` refactor that the guide names as its own issue.

## Lint

### 12. golangci-lint findings

30 findings in the root module and none in `sdk/go`, with `.golangci.yml` and golangci-lint v2.16.0.

| Linter | Count | Example |
|---|---|---|
| errcheck | 19 | `api/http/handlers.go:69`: the result of `Encode` is not checked |
| unused | 4 | `api/http/http.go:136`: `(*T).handle` is not used |
| unparam | 3 | `internal/cli/verify.go:54`: `runVerify` does not use `deps` |
| staticcheck | 3 | `internal/cli/events.go:58`: the type `io.Reader` can be left out |
| gocritic | 1 | `api/http/rules.go:125`: an `append` result goes to a different slice |

When these are fixed, change the default of `LINT_BASE` in the `Makefile` to empty, so that lint reports every line.

## Documentation

### 13. No `doc.go`, and comments that repeat the code (guide 7.1, 7.2, 7.3)

No package has a `doc.go`. The 42 production files hold 968 comment lines. Tiger's comment rule (TS-L14) reports 363 of them. The guide does not adopt that rule, so this number is a guide to where to look and not a target.

The warning about hash order has no test that fails when the order changes. Section 7.3 of the guide asks for that test before any comment about it is moved.

## Tiger findings the guide does not cover

Tiger is advice. These findings map to no rule in the guide, and they are listed so that the count adds up.

| Rule | Root | SDK | What it reports |
|---|---|---|---|
| TS-N07 | 28 | 9 | Two adjacent parameters share a type, so a caller can swap them |
| TS-S02, TS-V01 | 16 | 12 | A loop with no bound that Tiger can prove |
| TS-E06 | 7 | 3 | A function with three or more results |
| TS-C05 | 5 | 2 | A channel operation outside a `select`, which shutdown cannot interrupt |
| TS-S18 | 4 | 0 | A direct `panic` in a test helper |
| TS-D06, TS-D07 | 5 | 1 | A skipped test |
| TS-L05 | 2 | 0 | A constructor declared before its type |
| Others | 0 | 9 | TS-T10, TS-N08, TS-S23, TS-S06, TS-S01, TS-C12, one to three each |

Totals from `tiger check ./...`: 362 in the root module and 226 in `sdk/go`.
