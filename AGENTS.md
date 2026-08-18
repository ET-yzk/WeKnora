# AGENTS.md

WeKnora is a multi-component RAG / knowledge-base framework. This file covers the whole repo; the `cli/` subdirectory has its own detailed [AGENTS.md](cli/AGENTS.md).

## Components (each is a separate buildable unit)

| Component | Path | Language / toolchain |
|---|---|---|
| Server (`app`) | root module, entry `cmd/server/main.go` | Go 1.26, gin, DI via `internal/container` |
| CLI (`weknora`) | `cli/` — own Go module `github.com/Tencent/WeKnora/cli` | Go 1.26, cobra |
| SDK client | `client/` — own Go module `github.com/Tencent/WeKnora/client`, imported by `cli` via `replace` in `cli/go.mod` | Go 1.24 |
| Doc parser (`docreader`) | `docreader/` | Python ≥3.10, gRPC, deps via `uv` (`uv sync --locked`) |
| MCP server | `mcp-server/` | Python, PyPI package `tencent-weknora-mcp` |
| Frontend | `frontend/` | Node 22, Vue 3 + Vite + TDesign |
| anydoc parser engine | `third_party/anydoc-go/` — vendored Go module wrapping Rust | Rust, `go build -tags anydoc` |

`go build ./...` from the repo root builds only the server. `cli/`, `client/`, `docreader/`, `mcp-server/`, and `frontend/` each have their own build/test commands — run them from that directory.

## Prereqs / gotchas

- `.env` is required and is gitignored: `cp .env.example .env`. `docker compose` refuses to start without it, and `dev.sh` loads it.
- The server uses CGO (DuckDB, sqlite-vec). Do not build with `CGO_ENABLED=0`.
- anydoc is an optional in-process office-doc parser: build with `make anydoc-lib` (needs Rust) then `go build -tags anydoc ./cmd/server`. Docker builds default to linking it (`WITH_ANYDOC=1`).
- Auto-migration runs on startup; `AUTO_MIGRATE=false` disables, failures warn but do not block boot. Migrations live in `migrations/versioned/` (sequential `.up.sql`/`.down.sql`), managed with `make migrate-*` (requires the `migrate` CLI: `go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest`).

## Dev workflow (recommended)

Infra runs in Docker, app + frontend run locally:

```
make dev-start        # infra only: postgres(ParadeDB)+redis+docreader(+langfuse); optional profiles via DEV_ARGS
make dev-app          # local go run ./cmd/server (uses Air hot-reload if installed)
make dev-frontend     # local Vite dev server on :5173, proxies /api to :8080
```

For frontend-only work: `cd frontend && npm run dev`. `scripts/dev.sh` is the underlying script; `.env.local` optionally overrides `.env`.

## Testing

- Server: `go test ./...` (most unit tests use in-memory doubles: go-sqlmock, miniredis). Run per-package: `go test ./internal/application/service/...`.
- CLI: `cd cli && make test` (`go test ./...`), `make lint` (`go vet`). Acceptance goldens: `go test ./acceptance/contract/ -args -update`; live-server e2e is gated behind `-tags acceptance_e2e` + env vars and only runs in CI (`cli-e2e.yml`, opt-in).
- docreader: `cd docreader && uv sync && uv run python -m unittest discover -s tests -v`.
- mcp-server: `cd mcp-server && uv sync --extra test && uv run python -m unittest discover -s . -p "test_*.py" -v` (CI uses unittest deliberately — pytest imports `__init__.py` as a broken package root).
- Frontend: `cd frontend && npm test` (`tsx --test`) and `npm run type-check` (`vue-tsc`). CI also runs `npm run build`; `scripts/verify_frontend_pr.sh` replicates the CI sequence locally.
- CI matrix: `app.yml` (gofmt check + `go vet` + `go test` + `go build ./cmd/server`, excludes `cli/**`), `cli.yml` (3-OS), `frontend.yml`, `docreader.yml`, `mcp-server.yml`. App CI sets `LOG_FORMAT=""` so tests are independent of machine log config.

## Lint / format (Go)

- Formatting is **gofumpt** (stricter than `gofmt`), line length 120 (`.golangci.yml`, golangci-lint v2 format).
- `make lint` runs `golangci-lint run` — it will fail on the repo's large pre-existing backlog. CI only judges new issues (`--new-from-rev=origin/main`, `only-new-issues`). For a PR, run `golangci-lint run --new-from-rev=origin/main ./...` per module (root, cli, client).
- `make fmt` is `go fmt ./...` over the whole repo — run only on a clean worktree.

## Conventions

- Commits follow Conventional Commits (`feat:`/`fix:`/`docs:`/`test:`/`refactor:`). See PR template and Contributing in `README.md`.
- Frontend Terminology Correction Process: The user is not deeply familiar with frontend terminology and may describe frontend features/UX in imprecise, non-standard, or UI-user terms. When the user describes a frontend change: do NOT jump into code. First infer the user's intent, restate it in accurate frontend terms (component/page/layout/state/API-call layer), correct any inaccurate wording, and confirm understanding before implementing. Keep the correction concise and append the "user's words → accurate terms" pair to `clear.md` for later reference. Do not paste old entries into this file — record the method here, the content in `clear.md`.
- Server structure: `internal/handler` (HTTP, swagger-annotated gin routes) → `internal/application/service` (use cases) → `internal/application/repository` / `internal/infrastructure` (storage). DI wiring in `internal/container/container.go`.
- Docs are in Chinese in `docs/` and `website-docs/06-development/` (authoritative dev guide); `README*` are multilingual. Swagger is regenerated with `make docs` (`swag init`).
- `misc/dex-config.yaml` and `.env.example` document optional-service config; `docker-compose.dev.yml` lists all dev services and their env vars.

## AI-agent-facing contract

The `cli/` wire contract (JSON envelope, typed error codes, NDJSON streams, exit codes, `--dry-run`, MCP tool surface) is the authoritative agent contract. Read `cli/AGENTS.md` before touching CLI output shapes or error sites.
