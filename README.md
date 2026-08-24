<div align="center">

# vaultd

**A security-minded daemon that lets AI agents safely read and write your Obsidian vault.**

[![Go](https://img.shields.io/badge/Go-1.25-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Qdrant](https://img.shields.io/badge/Vector%20DB-Qdrant-DC382D)](https://qdrant.tech)
[![Obsidian](https://img.shields.io/badge/Obsidian-second%20brain-7C3AED)](https://obsidian.md)

*Single writer · Ownership enforcement · Hybrid semantic search · PARA-aware*

</div>

---

## Why

AI agents (chat interfaces, coding agents, custom tools) increasingly want to work
with your notes — but giving them raw filesystem access is a bad idea. **vaultd is
the single choke point** between AI and your vault:

- AI agents never touch the filesystem directly — every write goes through a
  token-authenticated HTTP API.
- Every AI-created note is marked (`generated-by` in frontmatter) and agents can
  only modify notes they own.
- When *you* edit a note — even one created by AI — ownership transfers to you,
  and AI can no longer overwrite your words.
- The semantic index stays in sync automatically, in both directions.

## Features

- **Ownership enforcement** — `generated-by` frontmatter marker; human edits
  transfer ownership; user-owned notes are untouchable by AI (`403`)
- **Hybrid retrieval** — dense embeddings + BM25-style sparse vectors fused with
  Reciprocal Rank Fusion in [Qdrant](https://qdrant.tech)
- **PARA-aware filtering** — filter search by any level of your folder hierarchy
  (`Areas/Vitality`, `Areas/Vitality/Running`, …)
- **Self-healing index** — SHA-256 content hashes make re-indexing idempotent;
  failed jobs retry with exponential backoff
- **Pluggable embeddings** — Ollama (local) or OpenAI (cloud), selected by config
- **Live sync** — recursive fsnotify watcher with per-path debouncing
- **Multi-agent identity** — per-agent bearer tokens; clients can't spoof who
  wrote what

## Architecture

```mermaid
flowchart LR
    subgraph clients ["AI Clients"]
        A1["Chat interfaces"]
        A2["Agents (Claude, pi, ...)"]
    end

    subgraph vaultd ["vaultd (single binary)"]
        API["HTTP API · bearer auth"]
        IX["Indexer · dedupe · chunk · embed"]
        W["Watcher · fsnotify + debounce"]
    end

    V[("Obsidian Vault")]
    Q[(Qdrant)]
    O["Ollama / OpenAI"]

    A1 & A2 -->|"HTTPS :8377"| API
    API -->|"write / delete"| V
    API -->|"search"| IX
    W -->|"human edits"| IX
    V -.->|"fsnotify"| W
    IX -->|"vectors"| Q
    IX -->|"embeddings"| O
```

**Data flow:**

1. **AI write** → API → markdown file written atomically with frontmatter →
   indexed immediately → content hash recorded. The fsnotify echo is a no-op.
2. **Human edit** → fsnotify → hash differs → re-index → if the note was
   AI-owned, the marker is stripped (ownership transfers).
3. **Search** → embed query → hybrid dense+sparse query with folder/tag filters →
   ranked results with snippets.

## Quick Start

### Docker Compose (recommended)

```bash
git clone <repo> && cd vaultd
cp deploy/config.docker.example.toml config.toml   # edit vault paths / ollama host
echo "VAULT_PATH=$HOME/Documents/vault" >> .env
echo "VAULTD_TOKEN_CLAUDE=<secret>"     >> .env
docker compose up -d --build
```

That's it — vaultd + Qdrant come up together:

- API published on `127.0.0.1:8377` only; bearer auth still required
- Notes written by AI are owned by your host UID (not root)
- Index state and Qdrant data persist across restarts
- Managing Qdrant elsewhere (e.g. Ansible)? Remove the `qdrant` service from
  `docker-compose.yml` and point `qdrant.url` at that host instead.

### Native binary + systemd

```bash
# prerequisites: Qdrant on 127.0.0.1:6334, Ollama (local or LAN)
cp deploy/config.example.toml ~/.config/vaultd/config.toml
export VAULTD_TOKEN_CLAUDE=<secret>

go build -o /usr/local/bin/vaultd ./cmd/vaultd
cp deploy/vaultd.service ~/.config/systemd/user/
systemctl --user daemon-reload && systemctl --user enable --now vaultd

vaultd doctor   # verify registry, Qdrant, and embedding provider connectivity
```

## Configuration

Config lives at `~/.config/vaultd/config.toml` (or mount as `/etc/vaultd/config.toml`
in Docker). Secrets resolve from env vars — nothing secret in the file.

| Section | Key | Default | Description |
|---|---|---|---|
| `[server]` | `host` / `port` | `127.0.0.1` / `8377` | API bind address |
| `[vault]` | `path` | *(required)* | Absolute path to the Obsidian vault |
| | `include_folders` | *(all)* | Folder allowlist, e.g. PARA top-levels |
| | `extensions` | `[".md"]` | File extensions to watch/index |
| `[index]` | `chunk_chars` / `overlap_chars` | `4000` / `200` | Long-note chunking |
| | `whole_note_max` | `8000` | Notes below this embed whole |
| `[embedding]` | `provider` | `ollama` | `ollama` or `openai` |
| | `model` | `nomic-embed-text` | Embedding model |
| | `base_url` | `http://127.0.0.1:11434` | Provider endpoint |
| | `vector_size` | `768` | Must match the model's output dims |
| | `sparse` | `true` | Enable BM25-style sparse vectors |
| `[qdrant]` | `url` | `http://127.0.0.1:6334` | gRPC endpoint |
| | `collection` | `vaultd` | Collection name |
| `[storage]` | `registry` | `~/.local/state/vaultd/registry.db` | bbolt metadata store |
| `[[agents]]` | `id` / `token` | — | Agent identity + bearer token |

Environment overrides: `VAULTD_QDRANT_URL`, `VAULTD_EMBEDDING_API_KEY`,
and `VAULTD_TOKEN_<AGENT_ID>` (tokens may also be written as `"env:VAR"` refs).

## API

All requests require `Authorization: Bearer <token>`. Each token maps to an
agent identity defined in config.

| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/v1/notes` | Create or update an AI-owned note |
| `GET` | `/v1/notes/{path}` | Fetch full markdown |
| `DELETE` | `/v1/notes/{path}` | Delete an AI-owned note |
| `POST` | `/v1/search` | Hybrid semantic search |
| `GET` | `/v1/health` | Dependency status (Qdrant, embedding provider) |

**Write**

```bash
curl -X POST http://127.0.0.1:8377/v1/notes \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "path": "Areas/Vitality/Running.md",
    "content": "# Tempo Run\n\nNotes from today...",
    "metadata": { "tags": ["running"], "area": "Vitality", "topic": "Running" }
  }'
```

**Search** — filtered to a folder subtree:

```bash
curl -X POST http://127.0.0.1:8377/v1/search \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{ "query": "lactate threshold", "top_k": 5,
        "filters": { "folder": "Areas/Vitality", "tags": ["running"] } }'
```

Errors return `{"error": {"code": "...", "message": "..."}}` with appropriate
status codes (`400`, `401`, `403`, `404`, `503`). Writes to user-owned notes fail
with `403 ownership_violation`.

## Development

```bash
go test ./...                          # unit tests (no services needed)
QDRANT_URL=http://127.0.0.1:6334 \
  go test ./internal/vectordb/ -v      # integration tests against real Qdrant

VAULTD_E2E=1 QDRANT_URL=http://127.0.0.1:6334 \
  VAULTD_OLLAMA_URL=http://10.0.1.200:11434 \
  go test ./internal/app/ -run E2E -v  # full E2E with real providers
```

### Project layout

```
cmd/vaultd/            CLI entrypoint (run, doctor)
internal/api/          HTTP server, auth middleware, handlers
internal/app/          wiring, retry queue, bootstrap orchestration
internal/indexer/      dedupe → chunk → embed → upsert pipeline
internal/watcher/      recursive fsnotify with debounce
internal/vectordb/     Qdrant client (dense + sparse, filters, RRF)
internal/embed/        provider interface + ollama/openai implementations
internal/registry/     bbolt index metadata (hashes, chunk IDs, ownership)
internal/config/       TOML config, env overrides, path allowlist
internal/chunker/      markdown-aware chunking with overlap
internal/sparse/       TF tokenizer → sparse vectors
internal/frontmatter/  YAML frontmatter parse/write
deploy/                systemd units + example configs
docs/superpowers/      design spec + implementation plan
```

## Design

The full design rationale — threat model, ownership rules, indexing pipeline,
and failure handling — lives in the
[design spec](docs/superpowers/specs/2026-08-10-vaultd-design.md).

---

<div align="center">

Made with ❤️ and [Superpowers](https://github.com/obra/superpowers)

*brainstormed · specified · planned · built test-first*

</div>
