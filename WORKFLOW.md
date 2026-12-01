# Project Workflow

Guidance for agents when working in this repository.

## Priorities

Fix bugs before adding features.
When proposing what to work on next, first check for open bugs (`gh issue list --label bug --state open`).
If any are open, propose working on them instead of new features or documentation.
An explicit request from the user takes precedence; do the requested work.

## Build and test

Prefer `go run` to `go build`:

```sh
go run ./cmd/fh  <command> ...   # idiomatic Go engine
go run ./cmd/fhc <command> ...   # byte-faithful C-port engine
```

`make build` puts the two binaries in `dist/local/`, which Git ignores.
Put every other scratch artifact, including game data you generate while testing, under `tmp/`.
Never write build artifacts or output files to the repository root.
`tmp/` is git-ignored, and `go.mod` has an `ignore` directive that keeps `./...` out of it.
Git does not track `tmp/`, so create it (`mkdir -p tmp`) before the first run in a fresh clone.

The checks, from the repository root:

```sh
gofmt -l .        # must print nothing
go vet ./...
go test ./...
make test-golden  # C-parity golden tests
```

Before committing, all of them must pass if the commit changes Go code, `go.mod`, or `go.sum`.
Documentation-only changes need no checks.

The golden tests skip silently when `testdata/cref/` has not been generated.
A skip is not a pass: if the commit touches `internal/game`, `cmd/fhc`, report output, or the RNG, run `make golden-ref` first (it needs the C engine built at `../Far-Horizons/build/fh`, on `v7.5.16`), and say in your report whether the golden tests ran or skipped.

## Engine boundaries

- Never change how `fhc` works (`internal/game`, `cmd/fhc`) until cutover (#61).
  Where it differs from C, fix it to match C. Any other change to what it does comes from an upstream release that it mirrors, never a Go-only fix.
- `fh` must match `fhc` on the `sp0X.rpt.tN` reports for the same seed and orders.
  Any difference is an `fh` bug.

CLAUDE.md has the full strategy.

## Bugs in the upstream C engine

We do not fix bugs in the upstream C engine (`../Far-Horizons/`, `playbymail/Far-Horizons`).
When you find one:

1. Open an issue in `playbymail/Far-Horizons`, labelled `bug` and assigned to `mdhender`.
   Give the version, the files and lines, a reproduction (or say it is read from the source), and a possible fix.
2. Wait for the maintainer to address it in an upstream release.
   Do not edit the C source, and do not work around the bug in `fhc` or `fh`: both keep matching the current C behaviour.
3. When a release fixes it, adopt that release as CLAUDE.md describes, and mirror the fix in `fhc` and `fh`.

## Verification

Tests are the first line: every change to Go code comes with tests, and `go test ./...` passes.

Use `/usr/bin/curl`, not Homebrew's, when calling local HTTPS endpoints behind Caddy (e.g., `fh serve`); only the system one trusts Caddy's local certificate authority.
If the public URL does not answer but the local listener does, Caddy is not running.
Ask the user to start it; never start it yourself.
Stop any server you start, so the port is free for the next run.

Report what you ran and what you saw.
If a check was skipped or failed, say so.

## Versioning

- Semantic versioning.
  The current version lives in `version.go` as a `semver.Version` literal (`Major`, `Minor`, `Patch`, `PreRelease`), from `github.com/maloquacious/semver`.
- **Every commit that changes Go code (including `go.mod` and `go.sum`) must bump the version in `version.go`.**
  Documentation-only commits are encouraged to bump it but are not required to.
- Choose the bump by the change: patch for fixes, minor for new features, major for any breaking change.
- Keep the `alpha` pre-release tag; don't change or drop it unless the user asks.
- `internal/game/version.go` is the C engine's version (`7.5.16`), not the project's.
  Don't bump it.

### Tags

- Don't create Git tags unless the user asks (for example, at the `fhc` cutover).

## Git workflow

- **Commit directly to `main`.**
  No feature branches or pull requests; history is the recovery mechanism.
  This replaces the earlier branch → PR → merge flow.
- Agents are authorized to commit and push each task to `origin` as it is completed, provided all checks pass and Go code changes include a version bump.
- One task per commit. Reference the issue in the subject (e.g., `script: add fh.turns() (#66)`) and close it from the body (`Closes #66`) when the commit finishes it.
- Never commit a database, generated golden data (`testdata/cref/`), or anything under `tmp/` or `dist/`.
- Agents are authorized to create GitHub issues and labels as needed.

## CI

Do not create GitHub Actions workflows or other GitHub CI actions.
Run the checks above locally instead.
