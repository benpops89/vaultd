# vaultd — AI-Assisted Second Brain Daemon

**Date:** 2026-08-10
**Status:** Approved design

## Problem

AI agents (chat interfaces, pi-style agents, custom tools) want to read from and write to an Obsidian vault. If agents write directly to the filesystem, there is no control: no ownership tracking, no automatic indexing, no single point of enforcement, and the semantic index can drift out of sync. The vault is a second brain organized with the PARA method (folders + nested sub-areas), and the owner wants AI content to be identifiable and AI actions constrained.

## Goal

A single Go daemon (`vaultd`) that is the **sole writer** to the vault on behalf of AI agents. It:

- Serves a token-authenticated HTTP API for all AI↔vault interaction (write, read, search, delete, health).
- Watches the vault with fsnotify so human edits keep the semantic index in sync.
- Enforces an ownership model: AI can only modify notes it (or another AI) created; human edits transfer ownership.
- Indexes every note into Qdrant (dense + sparse hybrid vectors) via a pluggable embedding provider (local Ollama or cloud OpenAI — decided at runtime by config).
- Uses content hashes so re-indexing is idempotent and deduped.

## Architecture

Approach: **event-driven monolith** — one Go binary, internal event pipeline. Qdrant is the only external dependency (plus the embedding provider).

### Components

- **Watcher service** — recursive fsnotify watch over the vault's included folders. Events debounced per path (~1s) and emitted as `ChangeEvent{path, kind}` onto an internal channel. CHMOD ignored. Newly created directories get watches added. RENAME → re-index under new path; REMOVE → delete vectors + registry entry.
- **Indexing service** — pipeline: read file → chunk (if over threshold) → embed via provider → upsert to Qdrant. Owns hash-based dedupe and ownership transfer. Consumes change events.
- **API server** — HTTP on `127.0.0.1`, bearer-token middleware. Handles AI writes, search, read, delete, health. The write path invokes the indexing service directly (immediate indexing, not waiting for fsnotify).
- **Embedding provider interface** — `Embed(texts []string) ([][]float32, error)` plus sparse-vector computation. Implementations: `ollama`, `openai`; selected by config.
- **Qdrant client** — collection management (dense + sparse vectors), upserts, hybrid search with payload filters.
- **Index registry** — embedded bbolt KV file; source of truth for dedupe and ownership.

### Data flow

1. **AI write** → API → write `.md` with frontmatter (incl. `generated-by`) → index immediately → record content hash (only after all chunks upsert successfully). fsnotify later fires on the same file; hash matches → no-op.
2. **User edit** → fsnotify → debounce → hash differs from registry → re-embed → if the note was AI-owned, strip `generated-by` (ownership transfer).
3. **Search** → embed query → hybrid dense+sparse search in Qdrant with folder-path filters → ranked results.
4. **Bootstrap** → on startup, ensure collection, scan included folders, hash every file, index missing/stale, prune vectors for deleted paths.

## Data Model

### Frontmatter conventions

The daemon manages these keys; all other frontmatter is passed through untouched. Outside of AI writes, the daemon's only file modification is stripping `generated-by` on ownership transfer — it never rewrites user files for any other reason.

- `generated-by: <agent-id>` — ownership marker (e.g., `claude`, `pi`, `my-eino-agent`). Absent = user-owned. Written on AI-created notes; stripped on detected human edits.
- `created` / `updated` — RFC3339 timestamps, set by the daemon on AI writes.

User-provided metadata (tags, `area:`, `topic:`, custom fields) is copied verbatim into the Qdrant payload for filtering.

### Index registry (bbolt)

`path → { content_hash, chunk_ids, generated_by, last_updated }`

- Dedupe and ownership checks never require a Qdrant query.
- Deletion: fsnotify delete → look up chunk IDs → remove from Qdrant → drop registry entry.

### Qdrant payload (per chunk vector)

`path` (vault-relative), `folder` (hierarchical segment array, e.g. `["Areas","Vitality","Running"]` — enables filter-at-any-level), `chunk_index`, `chunk_count`, `title`, `tags`, `area`, `topic`, `generated_by`, `updated`.

### Vectors

- Dense embedding per chunk (provider/model from config).
- Sparse BM25-style vector per chunk (simple TF tokenizer in Go; Qdrant accepts raw sparse vectors).
- Chunk point IDs are deterministic: `sha256(path + ":" + chunk_index)` → idempotent upserts.

### Hash dedupe

SHA-256 of file bytes. Any fsnotify event where the current hash matches the registry hash is a no-op (covers AI writes echoing back through fsnotify, Obsidian touching files on focus). Any mismatch is, by definition, a human change — re-embed, and transfer ownership if the note was AI-owned.

### Ownership rules

- AI write to an existing user-owned note → `403 ownership_violation`.
- AI write to an existing AI-owned note → allowed (overwrite; `generated-by` rewritten to current agent).
- AI write to a new path → created with marker.
- Human edit (hash change on an AI-owned note) → marker stripped, note becomes user-owned.
- AI delete → only AI-owned notes (same ownership rule).

## API

All endpoints on `127.0.0.1:PORT/v1/...`. Bearer-token auth middleware on all endpoints including health. Agent identity comes from the token: `config.toml` defines `[[agents]] id = "claude", token = "..."`. The token authenticates *and* determines `generated-by` — clients cannot spoof identity.

Error convention: `{ "error": { "code": "...", "message": "..." } }` with appropriate status (400, 403, 404, 500, 503).

### Endpoints

- `POST /v1/notes` — create or overwrite a note. Body: `path` (vault-relative), `content` (markdown body), `metadata` (tags, area, topic, custom frontmatter). Enforces ownership. Returns the note + confirmation it was indexed.
- `GET /v1/notes/{path}` — fetch a note's raw markdown (frontmatter + body).
- `POST /v1/search` — RAG retrieval. Body: `query`, `top_k`, optional `filters` (folder subtree e.g. `Areas/Vitality` or `Areas/Vitality/Running`, tags, area, topic), optional `include_generated_by`. Hybrid dense+sparse search. Returns ranked results: `path`, `score`, `snippet` (~500 chars around the best chunk), `generated_by`, `updated`.
- `DELETE /v1/notes/{path}` — delete an AI-owned note (ownership enforced).
- `GET /v1/health` — status of daemon, Qdrant connectivity, embedding provider reachability.

## Indexing Pipeline

### Chunking (C-lite)

- Whole-note embedding below configurable threshold (default `whole_note_max = 8000` chars ≈ 2000 tokens).
- Above threshold: split into `chunk_chars = 4000` char chunks with `overlap_chars = 200` overlap, preferring markdown-aware boundaries (blank lines/headings before hard cuts).

### Embedding

- Batched embedding calls (both Ollama and OpenAI support batching). Provider + model from config.
- `vector_size` config field validated on first embed (dims differ per model).
- Sparse vectors computed in-process: tokenizer (lowercase, strip punctuation, stopword list) + TF weights. Qdrant RRF-fuses dense + sparse.

### Watcher

- Per-path debounce (~1s).
- CHMOD ignored; CREATE/WRITE → hash-check → maybe re-embed; RENAME → re-index under new path; REMOVE → delete vectors + registry entry.
- Recursive: watches added for newly created directories.

### Bootstrap

- Ensure Qdrant collection exists (create with dense + sparse config if missing).
- Walk included folders, hash all included files, compare against registry → index missing/stale, prune vectors for paths that no longer exist.

### Error handling

- Provider/Qdrant unavailable: indexing jobs go to an in-memory retry queue with exponential backoff (configurable). AI writes still return success — the note exists on disk; indexing catches up. Search fails fast with `503` if the index path is down.
- A note's hash is recorded only after all its chunks upsert successfully — failed indexes retry on the next relevant event or backoff tick.

## Config & Deployment

Config file: `~/.config/vaultd/config.toml` (`--config` flag overrides).

```toml
[server]
host = "127.0.0.1"
port = 8377

[vault]
path = "/home/ben/Documents/vault"
include_folders = ["Areas", "Projects", "Resources", "Archives"]  # empty = all
extensions = [".md"]

[index]
chunk_chars = 4000
overlap_chars = 200
whole_note_max = 8000

[embedding]
provider = "ollama"            # "ollama" | "openai"
model = "nomic-embed-text"
base_url = "http://127.0.0.1:11434"
vector_size = 768
sparse = true

[qdrant]
url = "http://127.0.0.1:6333"
collection = "vaultd"

[storage]
registry = "~/.local/state/vaultd/registry.db"   # bbolt

[[agents]]
id = "claude"
token = "env:VAULTD_TOKEN_CLAUDE"   # or inline; env preferred
```

Secrets via env: `VAULTD_TOKEN_*` for agent tokens, `VAULTD_EMBEDDING_API_KEY` for cloud providers.

Deployment (Linux):
- `vaultd` as a systemd user unit: `Restart=on-failure`, structured `slog` logs to journald.
- Qdrant as its own systemd unit (single static binary from releases — no Docker).
- Ollama (if local embeddings) as its own service.
- CLI: `vaultd --config <path>` to run; `vaultd doctor` subcommand checking config validity, Qdrant connectivity, embedding provider reachability, and registry state.

## Testing

- **Unit tests** per package: chunker (threshold boundaries, markdown-aware splits, overlap), frontmatter read/write/strip, ownership enforcement, SHA-256 dedupe, sparse encoder (determinism, shapes), config parsing + env overrides.
- **Integration tests** against a real Qdrant (spins up in tests) + fake embedding provider: fsnotify → edit → debounce → assert registry updated, vectors upserted, ownership transferred; and a dedupe variant (daemon write → fsnotify echo → no re-embed).
- **API tests** via httptest: auth (bad/missing token → 401), ownership (AI overwriting user note → 403), search with folder filters, error shapes.
- **E2E smoke** (gated behind env var for real providers): boot daemon against temp vault with real Ollama/OpenAI — write, search, edit, verify.
- `vaultd doctor` doubles as a manual production smoke check.

## Out of Scope (v1)

- Multi-vault support (internally, vault is a first-class concept so this isn't an afterthought, but only one configured vault ships).
- Hybrid keyword search is included (sparse vectors), but no advanced reranking.
- No web UI; API only.
- No conflict *merging* — ownership transfer on human edit means AI never silently clobbers human work; AI writes are last-write-wins within AI-owned notes.
