# File index

Generated from first-line comments by `scripts/update_agents_file_index.py`. Do not edit below the heading.

- `.custom-gcl.yml`: Build the golangci-lint binary with the shared project linters.
- `.github/workflows/ci.yml`: Run tests and linters on pushes, pull requests, and automation requests.
- `.github/workflows/release-start.yml`: Publish the Go module through the shared maruel/release workflow after push CI.
- `.golangci.yml`: Static analysis and formatting rules for the Go code.
- `AGENTS.md`: commentcheck
- `Makefile`: Fix, verify, and test the Go linter and its file index.
- `README.md`: commentcheck
- `RELEASE_NOTES.md`: Pending commentcheck release notes
- `check.go`: Comment format checks and violation reporting.
- `check_test.go`: Tests for comment format checks.
- `cmd/commentcheck/main.go`: commentcheck CLI: package patterns, -fix reordering, violation report on stderr
- `cmd/commentcheck/main_test.go`: Command-line behavior tests for commentcheck.
- `commentcheck.go`: Checker entry point: package listing, syntax and type checks, non-generated file parsing, violation ordering
- `doclink.go`: Go doc link syntax and target resolution checks for exported doc comments.
- `fix.go`: Automatic fixes for comment format violations.
- `fix_test.go`: Tests for automatic comment fixes.
- `list_test.go`: Tests for Go package discovery.
- `plugin.go`: This file provides commentcheck as a golangci-lint module plugin. Point
- `plugin_test.go`: Tests for golangci-lint plugin registration.
- `pyproject.toml`: Locked Python development tools and repository script checks.
- `scripts/check-staged.sh`: Checks that the staged snapshot has a current file index.
- `scripts/install-git-hooks.sh`: Configures this checkout to run the repository's versioned Git hooks.
- `scripts/lint_binaries.py`: Lint git-tracked files for unexpected binary data and executable files.
- `scripts/update_agents_file_index.py`: AGENTS_INDEX.md generation, first-line topic validation
