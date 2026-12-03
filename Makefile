# Fix, verify, and test the Go linter and its AGENTS.md index.

.DEFAULT_GOAL := help

.PHONY: custom-gcl fix git-hooks help test verify

help:
	@printf '  %-14s - %s\n' 'make fix' 'Apply lint fixes, format Go source, and refresh the file index'
	@printf '  %-14s - %s\n' 'make verify' 'Run the static checks'
	@printf '  %-14s - %s\n' 'make test' 'Run Go tests with the race detector'
	@printf '  %-14s - %s\n' 'make git-hooks' 'Install Git hooks'

fix: custom-gcl
	@# The plugin fixes only within a file; the standalone fixer also moves code
	@# across files. It runs the version .custom-gcl.yml pins.
	@go run github.com/maruel/methodfilecheck/cmd/methodfilecheck@$$(awk '/maruel\/methodfilecheck$$/ {getline; print $$2}' .custom-gcl.yml) -fix ./...
	@./custom-gcl run --show-stats=false --fix ./...
	@go tool golangci-lint fmt
	@python3 scripts/update_agents_file_index.py

verify: custom-gcl
	@go tool release check
	@go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
	@./custom-gcl run --show-stats=false ./...
	@python3 scripts/update_agents_file_index.py --check
	@out=$$(go tool golangci-lint fmt --diff); [ -z "$$out" ] || { echo 'Go files need formatting (gofmt, goimports):' >&2; echo "$$out" >&2; exit 1; }
	@go mod tidy -diff

test:
	@go test -timeout=600s -race ./...

# commentcheck (see .golangci.yml) is a golangci-lint module plugin, so the
# Go linting must run through the custom binary built from this checkout.
custom-gcl: .custom-gcl.yml
	@version=$$(go list -m -f '{{.Version}}' github.com/golangci/golangci-lint/v2) && go tool golangci-lint custom --version "$$version"

git-hooks:
	@./scripts/install-git-hooks.sh
