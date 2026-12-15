# Pending commentcheck release notes
- The `commentcheck` command type-checks each package with the compiled
  export data of its dependencies, so it reports and fixes what the
  golangci-lint plugin does: `[pkg.Type].Member` links and references that do
  not resolve. When the dependencies do not build, it falls back to syntax.
- A link followed by more members, such as `[Result.Usage].FinishReason`, is
  reported, because go doc links one member level only. With type
  information, the message names the replacement, such as
  `[Usage.FinishReason]`. It has no automatic fix.
