# vaultd

A single Go daemon that is the **sole writer** to an Obsidian vault on behalf of AI
agents. Token-authenticated HTTP API for write/search/read/delete, fsnotify-driven
re-indexing of human edits, ownership enforcement via a `generated-by` frontmatter
marker, and hybrid dense+sparse search in Qdrant.

See [the design spec](docs/superpowers/specs/2026-08-10-vaultd-design.md) for the
full architecture.

## Components

- `cmd/vaultd` — CLI: `vaultd [--config path]`, `vaultd doctor [--config path]`
- `internal/api` — HTTP server (localhost, bearer token per agent)
- `internal/indexer` — chunk → embed → upsert pipeline, hash dedupe, ownership transfer
- `internal/watcher` — recursive fsnotify with debounce
- `internal/vectordb` — Qdrant (dense + sparse, RRF fusion, folder filters)
- `internal/embed` — pluggable providers: `ollama`, `openai`
- `internal/registry` — bbolt index metadata
- `internal/config`, `internal/chunker`, `internal/sparse`, `internal/frontmatter` — support packages
- `deploy/` — systemd units + example config

## Quick start

1. Install Qdrant (static binary from GitHub releases, or `docker run -p 6333:6333 -p 6334:6334 qdrant/qdrant`) and make sure it's up on `127.0.0.1:6334` (gRPC).
2. Start Ollama (or set `provider = "openai"` + `VAULTD_EMBEDDING_API_KEY`).
3. Copy `deploy/config.example.toml` to `~/.config/vaultd/config.toml` and edit.
4. Set agent tokens: `export VAULTD_TOKEN_CLAUDE=...`.
5. Build: `go build ./cmd/vaultd` → `sudo cp vaultd /usr/local/bin/`.
6. Install units: `cp deploy/vaultd.service deploy/qdrant.service ~/.config/systemd/user/ && systemctl --user daemon-reload && systemctl --user enable --now vaultd qdrant`.
7. Verify: `vaultd doctor`.

## API

All requests need `Authorization: Bearer <token>`.

- `POST /v1/notes` — `{"path","content","metadata":{"tags","area","topic","custom"}}`
- `GET /v1/notes/{path}` — full markdown
- `POST /v1/search` — `{"query","top_k","filters":{"folder","tags","area","topic","generated_by"}}`
- `DELETE /v1/notes/{path}` — AI-owned notes only
- `GET /v1/health`

Errors: `{"error":{"code","message"}}` (400/401/403/404/503).

## Ownership model

AI-created notes carry `generated-by: <agent>` in frontmatter. AI can only
modify/delete AI-owned notes. When a human edits an AI-owned note, vaultd strips
the marker and the note becomes user-owned. Content hashes make re-indexing
idempotent.

## Tests

- Unit: `go test ./...`
- Qdrant integration: `QDRANT_URL=http://127.0.0.1:6334 go test ./internal/vectordb/ -v`
- E2E (real providers): `VAULTD_E2E=1 QDRANT_URL=http://127.0.0.1:6334 go test ./internal/app/ -run E2E -v`

## Docker

Run the whole stack (vaultd + Qdrant) with compose:

```bash
cp deploy/config.docker.example.toml config.toml   # container paths, LAN ollama
echo "VAULT_PATH=$HOME/Documents/vault" >> .env
echo "VAULTD_TOKEN_CLAUDE=<secret>"     >> .env
docker compose up -d --build
```

- API published on `127.0.0.1:8377` only; bearer auth still required.
- The vault is bind-mounted read-write; notes written by AI are owned by your host UID (`user:` in compose).
- Index state persists in the `vaultd-state` volume; Qdrant data in `qdrant-data`.
- Managing Qdrant elsewhere (e.g. ansible)? Remove the `qdrant` service and point `qdrant.url` at that host.
