# rag-pipeline — session context

## What this is
A local RAG pipeline running entirely in Docker on Mac.
Built to expose semantic search over local code and public GitHub repos to Claude Code via MCP.

## Stack
| Component | Detail |
|-----------|--------|
| Embeddings | `nomic-embed-text` via Ollama (768-dim, ~300MB) |
| Vector store | PostgreSQL 16 + pgvector |
| MCP server | Go 1.22, stdio JSON-RPC 2.0 |
| Transport | Claude Code → `docker exec -i rag-mcp rag-mcp` |

## File structure
```
rag-pipeline/
├── .claude/
│   └── settings.json          — SessionStart hook: auto-starts containers on session open
├── Dockerfile
├── docker-compose.yml
├── go.mod
├── go.sum
├── README.md
├── internal/
│   ├── embedder/embedder.go   — Ollama /api/embed HTTP client
│   ├── chunker/chunker.go     — paragraph-aware splitter with overlap
│   ├── store/store.go         — pgvector upsert + cosine search
│   └── retriever/retriever.go — orchestrates ingest (local + GitHub) and query
└── mcp/
    └── server/main.go         — stdio MCP server, exposes 4 tools
```

## MCP tools
| Tool | Args |
|------|------|
| `rag_ingest_path` | `path` (container path under /repos), `ext_filter` |
| `rag_ingest_repo` | `repo_url` (public GitHub), `ext_filter` |
| `rag_query` | `question`, `top_k` (default 5) |
| `rag_list` | none |

## Claude Code config (~/.claude.json)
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

## Docker volumes (edit before first run)
In `docker-compose.yml` under `rag-mcp.volumes`, map your Mac paths into `/repos`:
```yaml
- ~/code:/repos/code:ro
- ~/projects:/repos/projects:ro
```

## First run
```bash
go mod tidy                        # generates go.sum
docker compose up -d --build       # builds MCP image, starts all 3 containers
docker compose ps                  # verify all running
```
Ollama pulls `nomic-embed-text` on first boot — wait ~1 min before ingesting.

## Known gaps / next tasks
- [ ] No PDF ingestion (chunker skips .pdf) — add if needed
- [ ] No re-index detection (files are always re-ingested on repeat calls)
- [ ] IVFFlat index requires ~1000 rows before it's useful — HNSW may be better for small corpora

## Conventions
- Go file headers: signature + purpose comment, max 50 lines with line count noted
- Prefer inline modern Go over intermediate variables
- All env config via RAG_DB, RAG_OLLAMA, RAG_MODEL (defaults in code work for docker-compose)
