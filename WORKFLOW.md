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
go run ./cmd/fh <command> ...
```

`make build` puts the `fh` binary in `dist/local/`, which Git ignores.
Put every other scratch artifact, including game data you generate while testing, under `tmp/`.
Never write build artifacts or output files to the repository root.
`tmp/` is git-ignored, and `go.mod` has an `ignore` directive that keeps `./...` out of it.
Git does not track `tmp/`, so create it (`mkdir -p tmp`) before the first run in a fresh clone.

The checks, from the repository root:

```sh
gofmt -l .        # must print nothing
go vet ./...
go test ./...
make test-behaviour  # the behaviour suite (also part of go test ./...)
```

Before committing, all of them must pass if the commit changes Go code, `go.mod`, or `go.sum`.
Documentation-only changes need no checks.

## Rule changes

`fh` is the only engine; `fhc` was retired at the `fhc-final` tag (#61).
A deliberate change to a rule of the game edits the expected values in `internal/engine/behaviour/expect_test.go` in the same commit, and says in the commit message what changed and why.
CLAUDE.md has the background.

## Bugs in the upstream C engine

The C engine in `../Far-Horizons/` (`playbymail/Far-Horizons`) is the reference for what the original game does, not a test oracle.
When you find a bug in it, open an issue in `playbymail/Far-Horizons`, labelled `bug` and assigned to `mdhender`, with the version, the files and lines, a reproduction (or say it is read from the source), and a possible fix.
Do not edit the C source.
Whether `fh` keeps the original behaviour or fixes it is a rule change (see above); ask the user.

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
- Releases carry no pre-release label; don't add one unless the user asks.

### Tags

- Don't create Git tags unless the user asks.

## Git workflow

- **Commit directly to `main`.**
  No feature branches or pull requests; history is the recovery mechanism.
  This replaces the earlier branch → PR → merge flow.
- Agents are authorized to commit and push each task to `origin` as it is completed, provided all checks pass and Go code changes include a version bump.
- One task per commit. Reference the issue in the subject (e.g., `script: add fh.turns() (#66)`) and close it from the body (`Closes #66`) when the commit finishes it.
- Never commit a database, or anything under `tmp/` or `dist/`.
- Agents are authorized to create GitHub issues and labels as needed.

## CI

Do not create GitHub Actions workflows or other GitHub CI actions.
Run the checks above locally instead.
Do not subscribe to, wait on or poll CI results after a push either: the repository runs no workflows, so the local checks are the only checks.
