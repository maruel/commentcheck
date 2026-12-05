# Pending commentcheck release notes

- Added doc-link checking for exported doc comments: unlinked `pkg.Symbol` and `Type.Method` references are reported so they use Go doc link syntax (`[pkg.Symbol]`, `[Type.Method]`).
- Building the plugin requires Go 1.27.3 and golang.org/x/tools v0.52.0.
