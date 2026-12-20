# Fix, verify, and test the Go linter and its AGENTS.md index.

.DEFAULT_GOAL := help
.DELETE_ON_ERROR:

GCL := custom-gcl$(if $(filter Windows_NT,$(OS)),.exe)

.PHONY: fix git-hooks help test verify

help:
	@printf '  %-14s - %s\n' 'make fix' 'Apply lint fixes, format Go source, and refresh the file index'
	@printf '  %-14s - %s\n' 'make verify' 'Run the static checks'
	@printf '  %-14s - %s\n' 'make test' 'Run Go tests with the race detector'
	@printf '  %-14s - %s\n' 'make git-hooks' 'Install Git hooks'

fix: $(GCL)
	@go mod tidy
	@# The standalone fixer can move methods across files.
	@go run github.com/maruel/methodfilecheck/cmd/methodfilecheck@$$(awk '/maruel\/methodfilecheck$$/ {getline; print $$2}' .custom-gcl.yml) -fix ./...
	@./$(GCL) run --show-stats=false --fix ./...
	@./$(GCL) fmt
	@uv run --locked ruff check --quiet --fix scripts
	@uv run --locked ruff format scripts >/dev/null
	@go tool shfmt -w $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/update_agents_file_index.py

# custom-gcl run also checks the gofmt and goimports formatters configured in
# .golangci.yml.
verify: $(GCL)
	@go tool release check
	@go mod tidy -diff
	@go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
	@./$(GCL) config verify
	@./$(GCL) run --show-stats=false ./...
	@uv run --locked ruff check --quiet scripts
	@uv run --locked ruff format --check --quiet scripts
	@go tool shfmt -d $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/lint_binaries.py
	@python3 scripts/update_agents_file_index.py --check

test:
	@go test -race ./...

# Build the linter with its plugins, including the one in this checkout.
$(GCL): .custom-gcl.yml Makefile go.mod $(filter-out %_test.go,$(wildcard *.go))
	@version=$$(go list -m -f '{{.Version}}' github.com/golangci/golangci-lint/v2) && \
		go tool golangci-lint custom --version "$$version"

git-hooks:
	@./scripts/install-git-hooks.sh
