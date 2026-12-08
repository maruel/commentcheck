# Pending commentcheck release notes

- Reject maintenance markers (`TODO`, `FIXME`, `XXX`, `HACK`) inside exported
  doc comments (including exported struct field and interface method comments)
  so they do not leak into `go doc` / `pkg.go.dev`. Detached comment blocks,
  function bodies, code blocks, quoted strings, URLs, and `BUG(uid):` notes are
  allowed.
