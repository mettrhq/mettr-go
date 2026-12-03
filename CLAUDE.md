# CLAUDE.md

The Go module `github.com/mettrhq/mettr-go` (package `mettr`; mettr is
always lower case): mettr for Go, with `net/http` middleware and adapters
for Gin (`mettrgin`) and Echo v5 (`mettrecho`), each a module of its own so
the core needs nothing beyond the standard library. Part of the mettr
project folder (`~/Projects/mettr`): the app is `../www` (read its
CLAUDE.md and `docs/spec.md`, section 6, for what an SDK does), the
Laravel SDK `../laravel` is the reference for what a server SDK sends;
`../python`, `../ruby` and `../js` (`@mettr/node`) are built the same way.

- Public, MIT. Repo `mettrhq/mettr-go`.
- Core: Go 1.23+ (`Request.Pattern` for the route). The HTTP client never
  follows a redirect. Never panics into the app: a failed batch answers
  false and is told to `OnError` without its events. Events go after
  `FlushInterval` (`time.AfterFunc`); `Close` sends what is left.
- The request's state lives in its context (`Begin`): `SetUser`,
  `SetRoute` and the client's `Event(ctx, ...)` read it. Panics are sent
  by type and panic on; `http.ErrAbortHandler` is not one.
- `mettrgin` and `mettrecho` require the core at a tag and use a `replace
  => ../` for local work (ignored by their users). Release: tag the core
  `v0.1.0`, then `mettrgin/v0.1.0` and `mettrecho/v0.1.0`.
- `sdk-contract.json` is a copy of the app's `resources/sdk-contract.json`;
  `client_test.go` holds `contract.go` to it. Copy it again when the app's
  changes.
- Gates in each module: `gofmt -l .` empty, `go vet ./...`, `go test -race
  -cover ./...` at 100% of statements.

## Working with the user

Same rules as the app: reply in Russian; code, docs and commits in English;
never `git push` or publish (a Go release is a pushed tag: the user's);
commit on `main` after each logical block, Conventional Commits, no Claude
attribution; Edit tool for edits.
