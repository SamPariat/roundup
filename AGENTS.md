# AGENTS.md

Go workspace: `shared` and `services/*` each own a go.mod. Run commands inside every module you touched.

## Format, lint, test (all must pass; CI and .githooks/pre-commit enforce them)
- `golangci-lint fmt ./...` (gofumpt + goimports) · `go vet ./...` · `golangci-lint run ./...` · `go test ./...`
- Never edit sqlc output in `*/db/`; regenerate with `make <svc>-sqlc`.
- Lint traps: blank line before return and around blocks (wsl, nlreturn); named constants, not magic numbers (mnd); wrap errors with %w; `t.Context()`/`t.Setenv` in tests.

## Clean code
- Replaced code is deleted, never deprecated.
- Shared code is used directly from main.go: no per-service wrappers or renames.
- New code copies its nearest sibling's shape and naming (e.g. adapters: `<Tech><Role>Adapter` in `<tech>_<role>_adapter.go`, clock as a `now` field tests overwrite).
- Doc comment on every package and exported name; comments say why.
- No Kafka, gRPC or Redis unless asked.
- Keep ROUNDUP-TASKS.md and ROUNDUP-DIRECTORY-STRUCTURE.md in sync with the code.

## Agents (new features and cleanup)
Run 2 subagents in parallel:
- Opus 5.5 (`claude-opus-5-5`), effort high: core logic and design; when cleaning, correctness review.
- Sonnet 5.5 (`claude-sonnet-5-5`), effort medium: wiring, tests, docs; when cleaning, simplification and lint.
Then apply their findings and rerun format, lint and test.
