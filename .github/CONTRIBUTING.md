# Contributing to gofeed v2

## Reporting a problem feed

Most gofeed bugs are "this feed parses wrong" bugs. Open an issue and include
the feed URL or, if the feed may change or disappear, the relevant XML/JSON
snippet. That's usually enough to work with.

## Before opening a pull request

Open an issue first — for bug fixes, so the problem is on record and the fix
has something to reference; for new features or behavior changes, so the
design can be discussed before you invest time in an implementation. Reference
the issue from your PR (e.g. `Fixes #123`).

CI runs the following on the two most recent Go releases; running them locally
first saves a round trip:

```bash
go build ./...
go vet ./...
staticcheck ./...        # go install honnef.co/go/tools/cmd/staticcheck@v0.8.2
go test -race -shuffle=on ./...
```

## Writing tests

Tests use the Go standard library (`testing`) with no third-party assertion
dependencies so `go.mod` stays minimal for downstream consumers:

- Add focused, table-driven unit tests in the package you changed
  (`gofeed_test.go`, `rss/parser_test.go`, `atom/parser_test.go`,
  `jsonfeed/parser_test.go`, `ext/...`, or `internal/xmlutil/`).
- Curated real-world sample feeds and golden outputs live in `testdata/samples/`
  (verified by `TestSampleFeeds` in `gofeed_test.go`).
- Public API additions should include runnable `Example*` tests in
  `gofeed_test.go` where appropriate.
