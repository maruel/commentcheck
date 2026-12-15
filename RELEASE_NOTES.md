# Pending commentcheck release notes

- `pkg.Symbol` references resolve against the imports of every file in the
  package, as `go doc` does, not only the comment's own file. A package name
  that two files import from different paths is ambiguous and is not linked.
- With type information, such as in the golangci-lint plugin, a `pkg.Symbol`
  reference whose package does not declare `Symbol` is not linked, and
  `pkg.Type.Member` becomes `[pkg.Type.Member]` in one pass.
- With type information, an unlinked `pkg.Symbol`, `pkg.Type.Member`, or
  same-package `Type.Member` reference that does not exist is reported, such
  as a method that moved to another type. It has no automatic fix. A member
  counts as present when the type has a field or method of that name,
  promoted ones included.
