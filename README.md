# rag-pipeline

Local RAG pipeline running entirely in Docker on your Mac.

| Component | Where |
|-----------|-------|
| PostgreSQL 16 + pgvector | Docker container |
| Ollama + nomic-embed-text | Docker container |
| MCP server (Go) | Docker container |
| Claude Code | Mac (host) — talks to MCP via `docker exec` |

---

## Setup

### 1. Start the stack

```bash
go mod tidy                   # generate go.sum if missing
docker compose up -d --build
```

First run pulls `nomic-embed-text` (~300MB) — give it a minute.

Check everything is up:

```bash
docker compose ps
```

### 2. Wire Claude Code to the MCP server

Add to `~/.claude.json` (create if it doesn't exist):

```json
{
  "mcpServers": {
    "rag": {
      "command": "docker",
      "args": ["exec", "-i", "rag-mcp", "rag-mcp"]
    }
  }
}
```

Restart Claude Code. The `rag_*` tools appear automatically.

The `.claude/settings.json` hook auto-starts the Docker stack when you open a Claude Code session in this directory — containers are started and waited on before the session begins. If MCP doesn't connect on first open, run `/mcp` to reconnect.

---

## Tools

| Tool | Description |
|------|-------------|
| `rag_ingest_path` | Index a local path mounted into the container |
| `rag_ingest_repo` | Clone a public GitHub repo and index it |
| `rag_query` | Semantic search, returns ranked chunks |
| `rag_list` | List all indexed sources |

---

## Local path mapping

Your Mac paths are mounted read-only into `/repos` inside the container.
Edit `docker-compose.yml` `rag-mcp.volumes` to match your actual directories:

```yaml
volumes:
  - ~/code:/repos/code:ro
  - ~/projects:/repos/projects:ro
```

Then use container paths when calling `rag_ingest_path`:

```
rag_ingest_path  path=/repos/code/my-project  ext_filter=.go,.md
```

---

## Indexing a GitHub repo

```
rag_ingest_repo  repo_url=https://github.com/user/repo  ext_filter=.go,.md
```

Repo is cloned inside the container, indexed, then deleted.
Chunks are labelled with the repo URL so you know where they came from.

---

## Changing the embedding model

To use `mxbai-embed-large` (better for long conceptual docs, 700MB):

1. Update ollama entrypoint in `docker-compose.yml` to pull `mxbai-embed-large`
2. Set `RAG_MODEL=mxbai-embed-large` on the `rag-mcp` service
3. Change `vector(768)` → `vector(1024)` in `internal/store/store.go`
4. `docker compose down -v && docker compose up -d --build` (clears old embeddings)

---

## Reset

```bash
# Stop only
docker compose down

# Full wipe (removes all indexed data)
docker compose down -v
```
