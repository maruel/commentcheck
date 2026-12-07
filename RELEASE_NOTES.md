# Pending commentcheck release notes

- Added doc-link checking with auto-fix for exported doc comments: unlinked `pkg.Symbol`, `Type.Method`, and exported CamelCase constant references are reported and bracketed, and broken Go doc links are reported (including imported-package links via `CheckTypes` and the golangci-lint plugin, which now uses `LoadModeTypesInfo`).
- Building the plugin requires Go 1.27.3 and golang.org/x/tools v0.52.0.
