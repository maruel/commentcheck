# Pending commentcheck release notes

- Doc comments must link named struct fields as they link methods:
  `Type.Field` and `[Type].Field` become `[Type.Field]`. A link to an embedded
  field, such as `[ReadWriter.Reader]`, is reported as broken, because `go doc`
  and pkgsite do not resolve it. `commentcheck -fix` and
  `golangci-lint run --fix` apply the new links.
