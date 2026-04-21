// Package retriever provides high-level ingest and query operations.
// New(store, embedder) *Retriever
// Retriever.IngestPath(ctx, root, extFilter) (int, error)   — walk local dir or file
// Retriever.IngestRepo(ctx, repoURL, extFilter) (int, error) — clone + walk
// Retriever.Query(ctx, question, topK) ([]store.Result, error)
// Line count: 105

package retriever

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/andrewhindle/rag-pipeline/internal/chunker"
	"github.com/andrewhindle/rag-pipeline/internal/embedder"
	"github.com/andrewhindle/rag-pipeline/internal/store"
)

// Retriever orchestrates chunking, embedding, and storage.
type Retriever struct {
	store    *store.Store
	embedder *embedder.Client
}

// New creates a Retriever.
func New(s *store.Store, e *embedder.Client) *Retriever {
	return &Retriever{store: s, embedder: e}
}

// IngestPath walks a local file or directory, indexing matching files.
// extFilter is a comma-separated list e.g. ".go,.md" — empty means all.
func (r *Retriever) IngestPath(ctx context.Context, root, extFilter string) (int, error) {
	exts := parseExts(extFilter)
	var total int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if len(exts) > 0 && !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "skip %s: %v\n", path, err)
			return nil
		}
		n, err := r.ingestFile(ctx, path, string(content))
		if err != nil {
			fmt.Fprintf(os.Stderr, "error %s: %v\n", path, err)
			return nil
		}
		total += n
		return nil
	})
	return total, err
}

// IngestRepo clones a public GitHub repo to a temp dir, indexes it, then removes it.
func (r *Retriever) IngestRepo(ctx context.Context, repoURL, extFilter string) (int, error) {
	tmp, err := os.MkdirTemp("", "rag-repo-*")
	if err != nil {
		return 0, fmt.Errorf("retriever: mktemp: %w", err)
	}
	defer os.RemoveAll(tmp)

	cmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", repoURL, tmp)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("retriever: git clone %s: %w", repoURL, err)
	}

	// Use repo URL as the source prefix so chunks are labelled by origin.
	return r.ingestDir(ctx, tmp, repoURL, extFilter)
}

// ingestDir walks dir and stores chunks with a logical source prefix.
func (r *Retriever) ingestDir(ctx context.Context, dir, sourcePrefix, extFilter string) (int, error) {
	exts := parseExts(extFilter)
	var total int
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if len(exts) > 0 && !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		source := sourcePrefix + "/" + rel
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		n, _ := r.ingestFile(ctx, source, string(content))
		total += n
		return nil
	})
	return total, err
}

// ingestFile chunks a single file and upserts embeddings.
func (r *Retriever) ingestFile(ctx context.Context, path, content string) (int, error) {
	chunks := chunker.Split(path, content)
	if len(chunks) == 0 {
		return 0, nil
	}
	texts := make([]string, len(chunks))
	idxs := make([]int, len(chunks))
	for i, c := range chunks {
		texts[i] = c.Text
		idxs[i] = c.Index
	}
	const batchSize = 32
	var allVecs [][]float32
	for i := 0; i < len(texts); i += batchSize {
		end := i + batchSize
		if end > len(texts) {
			end = len(texts)
		}
		vecs, err := r.embedder.EmbedBatch(ctx, texts[i:end])
		if err != nil {
			return 0, fmt.Errorf("retriever: embed: %w", err)
		}
		allVecs = append(allVecs, vecs...)
	}
	if err := r.store.Upsert(ctx, path, texts, idxs, allVecs); err != nil {
		return 0, fmt.Errorf("retriever: upsert: %w", err)
	}
	return len(chunks), nil
}

// Query embeds the question and returns the topK most relevant chunks.
func (r *Retriever) Query(ctx context.Context, question string, topK int) ([]store.Result, error) {
	vec, err := r.embedder.Embed(ctx, question)
	if err != nil {
		return nil, fmt.Errorf("retriever: embed query: %w", err)
	}
	return r.store.Search(ctx, vec, topK)
}

// parseExts returns a set from a comma-separated extension list.
func parseExts(filter string) map[string]bool {
	out := map[string]bool{}
	for _, x := range strings.Split(filter, ",") {
		x = strings.TrimSpace(strings.ToLower(x))
		if x != "" {
			out[x] = true
		}
	}
	return out
}
