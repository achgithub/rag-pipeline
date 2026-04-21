// mcp/server — stdio MCP server for Claude Code.
// Reads JSON-RPC 2.0 from stdin, writes to stdout.
// Tools: rag_query, rag_ingest_path, rag_ingest_repo, rag_list
// Env: RAG_DB, RAG_OLLAMA, RAG_MODEL
// Line count: 195

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/andrewhindle/rag-pipeline/internal/chunker"
	"github.com/andrewhindle/rag-pipeline/internal/embedder"
	"github.com/andrewhindle/rag-pipeline/internal/retriever"
	"github.com/andrewhindle/rag-pipeline/internal/store"
)

// ── JSON-RPC ──────────────────────────────────────────────────────────────────

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResp struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ── Tool schema helpers ───────────────────────────────────────────────────────

type toolDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	InputSchema toolSchema  `json:"inputSchema"`
}

type toolSchema struct {
	Type       string                `json:"type"`
	Properties map[string]schemaProp `json:"properties"`
	Required   []string              `json:"required,omitempty"`
}

type schemaProp struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

var tools = []toolDef{
	{
		Name:        "rag_query",
		Description: "Search the RAG knowledge base. Returns the most relevant text chunks for a question.",
		InputSchema: toolSchema{
			Type: "object",
			Properties: map[string]schemaProp{
				"question": {Type: "string", Description: "The question or search query"},
				"top_k":    {Type: "integer", Description: "Number of chunks to return (default 5)"},
			},
			Required: []string{"question"},
		},
	},
	{
		Name:        "rag_ingest_path",
		Description: "Index a local file or directory into the RAG knowledge base. The path must be inside /repos (mounted from your Mac).",
		InputSchema: toolSchema{
			Type: "object",
			Properties: map[string]schemaProp{
				"path":       {Type: "string", Description: "Absolute path inside the container e.g. /repos/my-project"},
				"ext_filter": {Type: "string", Description: "Comma-separated extensions to include e.g. .go,.md (empty = all non-binary)"},
			},
			Required: []string{"path"},
		},
	},
	{
		Name:        "rag_ingest_repo",
		Description: "Clone a public GitHub repo and index it into the RAG knowledge base.",
		InputSchema: toolSchema{
			Type: "object",
			Properties: map[string]schemaProp{
				"repo_url":   {Type: "string", Description: "Public GitHub repo URL e.g. https://github.com/user/repo"},
				"ext_filter": {Type: "string", Description: "Comma-separated extensions to include e.g. .go,.md (empty = all non-binary)"},
			},
			Required: []string{"repo_url"},
		},
	},
	{
		Name:        "rag_list",
		Description: "List all files and repos currently indexed in the RAG knowledge base.",
		InputSchema: toolSchema{Type: "object", Properties: map[string]schemaProp{}},
	},
}

// ── Main ──────────────────────────────────────────────────────────────────────

func main() {
	ctx := context.Background()

	s, err := store.New(ctx, envOr("RAG_DB", "postgres://rag:rag@postgres:5432/rag?sslmode=disable"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "store: %v\n", err)
		os.Exit(1)
	}
	defer s.Close()

	e := embedder.NewClient(
		envOr("RAG_OLLAMA", "http://ollama:11434"),
		envOr("RAG_MODEL", "nomic-embed-text"),
	)
	ret := retriever.New(s, e)

	enc := json.NewEncoder(os.Stdout)
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024*1024), 1024*1024)

	for scanner.Scan() {
		var req rpcReq
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			continue
		}
		if req.ID == nil {
			continue // notifications have no id — no response expected
		}
		enc.Encode(dispatch(ctx, req, ret, s))
	}
}

func dispatch(ctx context.Context, req rpcReq, ret *retriever.Retriever, s *store.Store) rpcResp {
	switch req.Method {
	case "initialize":
		return ok(req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "rag-pipeline", "version": "1.0.0"},
		})
	case "tools/list":
		return ok(req.ID, map[string]any{"tools": tools})
	case "tools/call":
		return callTool(ctx, req, ret, s)
	default:
		return errResp(req.ID, -32601, "method not found")
	}
}

func callTool(ctx context.Context, req rpcReq, ret *retriever.Retriever, s *store.Store) rpcResp {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return errResp(req.ID, -32600, "bad params")
	}

	switch p.Name {
	case "rag_query":
		var a struct {
			Question string `json:"question"`
			TopK     int    `json:"top_k"`
		}
		json.Unmarshal(p.Arguments, &a)
		if a.TopK <= 0 {
			a.TopK = 5
		}
		results, err := ret.Query(ctx, a.Question, a.TopK)
		if err != nil {
			return errResp(req.ID, -32000, err.Error())
		}
		var sb strings.Builder
		for i, r := range results {
			fmt.Fprintf(&sb, "[%d] score=%.4f\n%s\n\n", i+1, r.Score,
				chunker.FormatChunk(chunker.Chunk{Source: r.Source, Index: r.ChunkIndex, Text: r.Text}))
		}
		return text(req.ID, sb.String())

	case "rag_ingest_path":
		var a struct {
			Path      string `json:"path"`
			ExtFilter string `json:"ext_filter"`
		}
		json.Unmarshal(p.Arguments, &a)
		n, err := ret.IngestPath(ctx, a.Path, a.ExtFilter)
		if err != nil {
			return errResp(req.ID, -32000, err.Error())
		}
		return text(req.ID, fmt.Sprintf("indexed %d chunks from %s", n, a.Path))

	case "rag_ingest_repo":
		var a struct {
			RepoURL   string `json:"repo_url"`
			ExtFilter string `json:"ext_filter"`
		}
		json.Unmarshal(p.Arguments, &a)
		n, err := ret.IngestRepo(ctx, a.RepoURL, a.ExtFilter)
		if err != nil {
			return errResp(req.ID, -32000, err.Error())
		}
		return text(req.ID, fmt.Sprintf("indexed %d chunks from %s", n, a.RepoURL))

	case "rag_list":
		sources, err := s.ListSources(ctx)
		if err != nil {
			return errResp(req.ID, -32000, err.Error())
		}
		return text(req.ID, "Indexed sources ("+fmt.Sprint(len(sources))+"):\n"+strings.Join(sources, "\n"))

	default:
		return errResp(req.ID, -32601, "unknown tool: "+p.Name)
	}
}

func ok(id, result any) rpcResp  { return rpcResp{JSONRPC: "2.0", ID: id, Result: result} }
func text(id any, t string) rpcResp {
	return ok(id, map[string]any{"content": []map[string]any{{"type": "text", "text": t}}})
}
func errResp(id any, code int, msg string) rpcResp {
	return rpcResp{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}
func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
