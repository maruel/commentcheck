# Pending commentcheck release notes

- `Check` and `FixPackage` take a `*Package`. Pass `&pkgs[i]` for the packages
  that `ListPackages` returns.
- Doc comments must link exported same-package types, functions and variables
  whose name has two capitals or more, such as `FieldError`, as constants
  already did. A name that ends a sentence is no longer skipped. A leading `*`
  moves into the link, as in `[*FieldError]` and `[*bytes.Buffer]`, and
  `[Type].Method` becomes `[Type.Method]`. `commentcheck -fix` and
  `golangci-lint run --fix` apply these links.
