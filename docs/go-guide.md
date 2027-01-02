# Go guide

This guide says how Go is written in ledgerly. It covers the server module, the command-line client and the Go SDK in `sdk/go`. A person and an agent follow the same rules.

This file is the single source of truth. `CLAUDE.md`, `CONTRIBUTING.md` and the agent files point here and do not repeat the rules. To change a rule, change this file in its own pull request.

Every rule has a reason. If a rule's reason does not hold for your case, say so in the pull request. Do not skip the rule without saying so.

The rules follow the Go practice of [querator](https://github.com/kapetan-io/querator). The examples are from ledgerly's own code.

## 1. Code that is older than this guide

Much of the code was written before this guide. The counts are in [go-guide-violations.md](go-guide-violations.md).

- Code you write follows this guide, in old files too.
- Do not convert old code in a pull request that does something else. A conversion is its own pull request, one rule at a time. A reviewer can then see that behaviour did not change.
- A conversion never changes a hashed field, the hash order, or a tenant check. Section 9 says why.

## 2. Construction

### 2.1 A constructor is `New(ctx, conf Config) (*Thing, error)`

A constructor takes one `Config` struct and returns an error. It fills each zero field of the config with its default.

```go
type Config struct {
	Log           *slog.Logger
	Now           func() time.Time
	FlushInterval time.Duration
	ChainSize     int
}

func New(ctx context.Context, conf Config) (*Server, error) {
	conf.Log = cmp.Or(conf.Log, slog.Default())
	conf.FlushInterval = cmp.Or(conf.FlushInterval, 5*time.Second)
	conf.ChainSize = cmp.Or(conf.ChainSize, 100)
	if conf.Now == nil {
		conf.Now = time.Now
	}
	// ...
}
```

**Why:** a caller sets only the fields it cares about, and a test builds the thing with two lines. A constructor that can fail returns that failure to a caller who can act on it.

`httpapi.New(ctx, conf)` follows this (`api/http/http.go:96`). It used to take five arguments, and `DefaultConfig()` held the defaults. A caller that forgot `DefaultConfig()` got a queue of size zero. Defaults inside `New` remove that mistake.

### 2.2 No panics

Production code does not call `panic`. A function that can fail returns an error.

**Why:** a panic in a library takes the decision away from the caller. An audit log that stops with a stack trace cannot flush the events it has already accepted with a 202.

`main` is the one place that may end the process. It prints the error and calls `os.Exit(1)` (`cmd/ledgerly/main.go:16`).

### 2.3 No setup in `init`

`init` builds no logger, opens no connection and reads no environment variable. Setup happens in `New`.

**Why:** `init` runs when a package is imported, before `main` and before any test can change an input. It cannot return an error, so its only way to fail is a panic.

`service.New` sets the logger and opens the storage backend, and returns an error to its caller (`service/service.go:42`). Section 4.1 says where the logger comes from.

An `init` that fills a fixed lookup table from constants is allowed. It has no input and cannot fail.

## 3. Naming

### 3.1 A type's name says what it is

Name a struct for what it is: `Server`, `Service`, `Worker`. Do not name it `T`.

**Why:** `http.T` and `service.T` read as "some type" in a stack trace, in a log line and in a search. Only those two types used the old rule, so the rule is dropped.

### 3.2 `Config`, `Options` and `Args`

- **`Config`** builds an instance. It goes to a constructor.
- **`Options`** holds the optional arguments of one call. Every field has a default.
- **`Args`** holds the required arguments of one call, when the list would not fit on one line.

**Why:** the suffix tells a reader whether a field may be left empty, without opening the function.

`storage.FetchOptions` already follows this (`internal/storage/storage.go:30`): an empty value means all blocks, with no limit.

The SDK in `sdk/go` keeps its functional options. Changing them breaks its public API, and callers outside this repository depend on that API.

### 3.3 Time names

- A **deadline** is a point in time and has type `time.Time`: `LeaseDeadline`.
- A **timeout** is a length of time and has type `time.Duration`: `WriteTimeout`.
- An **at** is when something happened, as a `time.Time` in UTC: `OccurredAt`, `UpdatedAt`.

**Why:** the name then gives the type and the unit. This matches the standard library: `context.WithDeadline` takes a time and `context.WithTimeout` takes a duration.

## 4. Dependencies arrive through `Config`

### 4.1 The logger is `*slog.Logger`, passed in

A type gets its logger from its `Config`. The default is `slog.Default()`. No package has a logger in a package-level variable.

**Why:** a test can pass a logger that writes to the test's output, or one it can read back. A package-level logger is shared by every test in the process.

`log/slog` is in the standard library. The server and the SDK both use it. `httpapi.New` and `service.New` fill an empty `Config.Log` with `slog.Default()` (`api/http/http.go:89`, `service/service.go:44`).

### 4.2 The clock is passed in

Code does not call `time.Now()`. It calls the `Now func() time.Time` it got from its `Config`. The default is `time.Now`.

**Why:** `OccurredAt` is one of the hashed fields. With a fixed clock, a test builds the same chain with the same hashes on every run and compares them exactly. With the real clock, a test can only check that a hash exists.

The command-line client already does this. `cli.Deps` carries `Now` (`internal/cli/root.go:19`), and its tests set it. `audit.NewEvent` reads the real clock (`internal/audit/events.go:23`).

## 5. Errors

### 5.1 A wrap names the call that failed

When a call to code outside this module fails, wrap the error with the name of that call.

```go
pool, err := pgxpool.NewWithConfig(ctx, config)
if err != nil {
	return nil, fmt.Errorf("during pgxpool.NewWithConfig(): %w", err)
}
```

**Why:** the message leads straight to a line of code. A search for `pgxpool.NewWithConfig(` finds the call. A description such as "connecting to postgres" (`db/db.go:32`) fits three different calls in that file.

Add values a reader needs after the call name: `"during tx.Exec() for event %d of chain %s: %w"`.

### 5.2 An error from this module is returned as it is

When the failed call is in ledgerly's own module, return its error without adding text.

**Why:** the function that met the outside world already named the call. A second and third wrap give a message like "connecting: creating pool: during pgxpool.NewWithConfig(): ...". The added words say nothing the first wrap did not.

So `service.New` returns the error of `db.NewPool` as it is (`service/service.go:54` wraps it today).

### 5.3 Errors a client reads are typed, and live in one package

This rule is a target. The `api/http` code does not follow it yet, and that work is its own issue.

An error has one of two kinds:

- **A client error** tells the caller what they did wrong. It is a typed value with a status code and a fixed message. Every client error is defined in one package.
- **An internal error** is anything else. The server logs it with its details and answers 500 with a fixed text.

**Why:** today a handler chooses the status and the text at each of 32 `http.Error` calls. One of them sends `err.Error()` to the client (`api/http/handlers.go:53`), and that text can describe the inside of the server. With one package of client errors, nothing leaves the server unless someone wrote it to be read.

## 6. Goroutines

### 6.1 Every goroutine starts through a group that waits for it

Start a goroutine with `wg.Go(...)` on a `sync.WaitGroup` that the owner holds. Shutdown waits for the group. Do not write a bare `go` statement.

```go
func (w *Worker) Start(ctx context.Context) {
	ctx, w.cancel = context.WithCancel(ctx)
	w.wg.Go(func() { w.run(ctx) })
}

func (w *Worker) Stop() {
	w.cancel()
	w.wg.Wait()
}
```

**Why:** the worker's last flush on shutdown is what keeps accepted events from being lost. If nothing waits for that goroutine, the process can exit in the middle of the flush.

The worker already waits, with `wg.Add(1)` and `go w.start(ctx)` (`internal/audit/worker.go:63`). `wg.Go` does the same in one line and cannot miss the `Add`. The server's listen goroutine has no owner (`service/service.go:109`).

### 6.2 A package that starts goroutines checks for leaks

A package that starts a goroutine has a `TestMain` that calls `goleak.VerifyTestMain(m)`.

**Why:** a goroutine that outlives its test is a goroutine that outlives shutdown in production. The check finds it on the day it is written.

## 7. Comments and documentation

### 7.1 Each package has a `doc.go`

A package's `doc.go` says what the package is for, what it guarantees, and what a caller must know before using it. Longer explanation goes there, not beside the code.

**Why:** a reader finds the explanation in one known place. `go doc` and pkg.go.dev show it.

### 7.2 A comment says why

A comment explains a reason the code cannot show: a constraint, an ordering that matters, a choice that looks wrong and is not. A comment does not repeat what the next line does.

**Why:** `// Create HTTP server` over `server := &http.Server{` adds nothing and goes stale. The comment at `service/service.go:47` earns its place: it says a broken connection string must stop startup, because an audit log must not fall back to memory without saying so.

This guide does not ban comments inside a file. Ledgerly has comments that carry real warnings, and section 7.3 says where those should end up.

### 7.3 An invariant lives in a test

When a comment says "this must never change", write the test that fails when it changes. Then the comment may point to the test.

**Why:** a comment cannot fail a build. `CLAUDE.md` warns that a change to a hashed field or to the hash order breaks every stored chain. A test that hashes a fixed event and compares the result with a stored hash turns that warning into a failed check.

## 8. Tests

### 8.1 A test names one rule and fails when that rule breaks

Before you write a test, say the rule it protects in one sentence: "a block of another tenant is not found". Ask whether the test fails with the bug present. If it does not, it is not a test.

**Why:** every test is read, kept passing through each refactor, and run on each merge. A test with no rule has those costs and protects nothing.

A reviewer gives each new or changed test one verdict: KEEP, DELETE or MERGE, with a one-line reason.

### 8.2 Test through the public API first

Write a test against what a caller uses: the HTTP API, the command-line client, the SDK, or a package's exported functions. Write a test of one inner function only for logic the public API cannot reach in a practical way.

**Why:** a test through the public API keeps passing when the code behind it is rewritten. That is what lets the rest of this guide be applied to old code safely.

### 8.3 Tests are in an external `_test` package

A test file in package `audit` declares `package audit_test`.

**Why:** the test can then use only exported names, as a caller does. It cannot depend on a private field that a refactor will rename.

When a test must reach a private name, export it for tests only in a file named `export_test.go`. That file is the list of everything the tests reach into.

### 8.4 Assertions use testify

Use `require` when the test cannot go on after a failure, and `assert` when it can.

```go
block, err := store.FetchBlock(ctx, tenantID, blockID)
require.NoError(t, err)
assert.Equal(t, want.Chain.ID, block.Chain.ID)
```

**Why:** the failure message shows both values without hand-written format strings. The choice between `require` and `assert` states whether the next lines still mean anything.

### 8.5 Group cases with nested `t.Run`, and name them in CamelCase

One top-level test covers one area. Its cases are subtests. Names have no underscores.

```go
func TestStorage(t *testing.T) {
	t.Run("FetchBlock", func(t *testing.T) {
		t.Run("OtherTenantNotFound", func(t *testing.T) { /* ... */ })
	})
}
```

A case can also be a named function that the group lists, as in `t.Run("OtherTenantNotFound", testFetchBlockOtherTenantNotFound)`. Its name is `test`, then the area, then the case.

**Why:** the full name `TestStorage/FetchBlock/OtherTenantNotFound` reads as a path, and `go test -run` can select any level of it. Go replaces a space in a subtest name with an underscore, so names without either are the same in the code and in the output.

### 8.6 One storage suite runs against every backend

The rules of the `Storage` interface and of the `RuleStore` interface are written once, in package `internal/storage/storagetest`, as functions that take a way to build a store. Each backend's test package calls `storagetest.RunStorage` and `storagetest.RunRuleStore`. The suite runs once for the memory backend and once for Postgres.

**Why:** two sets of tests for one interface drift apart. Before the suite, the rule that another tenant's block is not found was written twice by hand, and the memory tests had no case for `Limit`. One suite means a rule that holds for one backend is checked for both.

A test that is true for only one backend stays in that backend's package. Surviving a restart is an example.

The Postgres run is skipped unless `LEDGERLY_TEST_DSN` is set, as it is today.

### 8.7 Tests use a fixed clock

A test passes its own `Now` to the code under test. It does not sleep, and it does not compare a time with "about now".

**Why:** section 4.2. The test is then exact and does not fail on a slow machine.

## 9. Ledgerly's own rules

These rules come from what ledgerly is. No rule earlier in this guide overrides them.

- **Hashing is fixed.** The hashed fields, their order, the sorted map keys and the genesis hash do not change. A change breaks verification of every chain already stored.
- **The tenant ID comes from the token.** It never comes from a request body, and every storage call takes it. A read or write across tenants is the one bug this product cannot have.
- **Domain operations return a new value.** `AppendEvent(chain, e)` returns a new chain and leaves its argument alone. Keep functions in `internal/audit` in that style, so a caller can hold a chain while another is being built from it.
- **Tests run with `-p=1`.** The end-to-end tests start real HTTP servers. Keep the flag.

## 10. Tooling

Run `make ci` before you ask for a review. It runs the same checks as CI.

| Target | What it runs | Blocks a merge |
|---|---|---|
| `make tidy` | `go mod tidy` in both modules, then fails if a `go.mod` or `go.sum` changed | Yes |
| `make lint` | golangci-lint on both modules, with `.golangci.yml` | Yes |
| `make test` | `go fmt`, `go vet`, the tests of both modules with `-race`, and the web tests | Yes |
| `make ci` | `tidy`, `lint`, then `test` | Yes |
| `make tiger` | [Tiger](https://github.com/kapetan-io/tiger) on both modules | No |

**Lint reports every line.** To see only the lines changed since a ref, run `make lint LINT_BASE=origin/main`.

**Why `-race`:** the write path hands events from a request to a worker goroutine. A data race there can corrupt a chain without failing a test.

**Why the tidy check:** a `go.mod` that `go mod tidy` would change means a dependency was added or dropped by hand. The next person's build then differs from yours.

**Tiger is advice.** Tiger is a static analyzer for rules this guide shares: owned goroutines, an injected clock, external test packages, errors that are not dropped. It also reports rules this guide has not adopted, such as no comments below the package line. Read its findings for code you wrote. It does not block a merge.

Install Tiger once:

```bash
go install github.com/kapetan-io/tiger/cmd/tiger@latest
```
