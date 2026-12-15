# commentcheck

commentcheck reports invalid Go declaration comments and detached doc comments
that look like they belong to a declaration in the same file:

- An exported function, method, or type must carry a doc comment starting with
  its name. Constants, variables, and methods on unexported receivers are
  exempt, as are methods implementing well-known standard library interfaces
  (`String`, `Error`, `Read`, `Write`, `Close`, `Unwrap`, …), like revive's
  exported rule. Test files only need doc comments on detached comments.
- A comment group that names a declaration further below in the same file and
  is separated from it by blank lines only is a doc comment that lost its
  attachment. It is reported whether it names the next declaration (detached
  by a blank line) or another one (misplaced before a different declaration).
- Exported doc comments referencing symbols of a package that any file of the
  package imports (`pkg.Symbol`),
  same-package methods and named struct fields (`Type.Member`), or exported
  same-package names with two capitals or more (`KindText`, `FieldError`,
  `NewClient`) must use Go doc link syntax (`[pkg.Symbol]`, `[Type.Member]`,
  `[KindText]`). A leading `*` joins the link (`[*FieldError]`), and
  `[Type].Member` becomes `[Type.Member]`. A single word such as `Client`
  reads as prose and is not reported, nor is a declaration's own name, a
  method's receiver, a generic instantiation (`Box[T]`), or a product or
  protocol name such as `WebSocket` or `GitHub`. Bracketed Go doc links that
  do not resolve to a declared symbol, method, or named field are reported
  too; like `go doc`, an embedded field is not a link target. When type
  information is loaded, such as in the golangci-lint plugin, imported
  packages are verified, and an unlinked `pkg.Symbol` or `Type.Member`
  reference that does not exist is reported without a fix. A link followed
  by more members, such as `[Result.Usage].FinishReason`, is reported too,
  because go doc links one member level only; with type information the
  message names the replacement, such as `[Usage.FinishReason]`. The
  `commentcheck` command loads type information from the compiled
  dependencies and falls back to syntax when they do not build. Code blocks,
  URLs, quoted strings, Markdown links, and parameter lists are ignored.
- Exported doc comments must not contain maintenance markers (`TODO`, `FIXME`,
  `XXX`, `HACK`), which leak into generated Go documentation and reflow into
  prose. Move them into a detached comment block above the doc comment or into
  a function body. Code blocks, quoted strings, URLs, and `BUG(uid):` notes are
  ignored.
- Comments starting with a directive (`//go:…`, `//+build`) are ignored, as
  are generated files.

Every detached-comment and doc-link violation comes with a mechanical fix, so
comments are re-attached, relocated, or bracketed automatically: moved comments
keep their exact lines, blank line padding is preserved, and edited files are
rewritten gofmt clean or not at all. Missing, misnamed, and TODO-bearing doc
comments are report-only.

## Command line

```bash
# Check the module in the current directory.
go install github.com/maruel/commentcheck/cmd/commentcheck@latest
commentcheck ./...

# Re-attach and move the comments in place to resolve the violations.
commentcheck -fix ./...
```

## golangci-lint

The package ships a [golangci-lint module
plugin](https://golangci-lint.run/docs/plugins/module-plugins/). The checked-in
[plugin config](.custom-gcl.yml) and [linter config](.golangci.yml) are the
current examples. Run `make custom-gcl && ./custom-gcl run ./...` here.

The plugin carries suggested fixes for detached comments, so
`./custom-gcl run --fix` reorders the comments automatically.

## License

Apache 2.0; see the LICENSE file.
