# Contributing to ledgerly

Read [docs/go-guide.md](docs/go-guide.md) before you write Go here. It holds every Go rule and the reason for each one. This file only says how to build, check and send a change.

## What you need

- Go, at the version in `go.work`.
- Node 24, for the tests in `web/`.
- Optional: Docker, for the Postgres tests.
- Optional: [Tiger](https://github.com/kapetan-io/tiger), a static analyzer whose findings are advice.

## Check a change

Run this before you ask for a review. CI runs the same command.

```bash
make ci
```

`make ci` runs three steps in order:

1. `make tidy` fails if `go mod tidy` would change a `go.mod` or `go.sum`.
2. `make lint` runs golangci-lint on the lines you changed since `origin/main`.
3. `make test` runs `go fmt`, `go vet` and the tests of both Go modules with the race detector, then the web tests.

To run one test:

```bash
go test -v -run TestName ./api/http/
```

To run the Postgres tests, start a database you can throw away, then run them. The tests create and drop schemas in the database they are given.

```bash
docker run --rm -d -p 5433:5432 -e POSTGRES_PASSWORD=test postgres:17
```

```bash
make test-postgres
```

Optional: to see Tiger's advice, run `make tiger`.

## Send a change

1. Work on a branch. Nobody pushes to `main`.
2. Write the failing test first, then the code that makes it pass.
3. Keep a pull request to one purpose. A change that converts old code to the guide is its own pull request.
4. Write a short commit subject in the imperative: "Cap event bodies at 1 MiB".
5. Open the pull request against `main` and name the issue it belongs to.

## Where things are

- [README.md](README.md): what ledgerly is and how to run it.
- [CLAUDE.md](CLAUDE.md): the architecture and the known gaps.
- [docs/adr/](docs/adr/): decisions and their reasons.
- [docs/agents/roster.md](docs/agents/roster.md): how agents work on an issue here.
