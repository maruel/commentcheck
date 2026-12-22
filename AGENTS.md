# commentcheck

Install Go, Python 3.12 or later and uv. Run scripts with `python3` and ruff with `uv run --locked`.

Go comment checker and golangci-lint plugin. Run `make fix`, `make verify`, and `make test` after changes; `make fix` also refreshes the file index.

When a change affects linter or plugin users, record the outcome and any upgrade
steps in [RELEASE_NOTES.md](RELEASE_NOTES.md) in the same change.

## File index

[AGENTS_INDEX.md](AGENTS_INDEX.md) maps source files to their topics; nested
`AGENTS_INDEX.md` files cover large subdirectories. Read it to choose which files to open
before you list directories or search the repository.
