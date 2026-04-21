// Package store manages chunk persistence and cosine similarity search via pgvector.
// New(ctx, connStr) (*Store, error)     — connects, runs migration
// Store.Upsert(ctx, source, texts, idxs, vecs) error
// Store.Search(ctx, vec, topK) ([]Result, error)
// Store.ListSources(ctx) ([]string, error)
// Store.DeleteSource(ctx, source) error
// Line count: 112

package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store wraps a pgxpool with RAG-specific queries.
type Store struct {
	pool *pgxpool.Pool
}

// Result is a retrieved chunk with its cosine similarity score.
type Result struct {
	Source     string
	ChunkIndex int
	Text       string
	Score      float64
}

// New opens a pool and runs schema migration.
func New(ctx context.Context, connStr string) (*Store, error) {
	pool, err := pgxpool.New(ctx, connStr)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	s := &Store{pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: migrate: %w", err)
	}
	return s, nil
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

const schema = `
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS rag_chunks (
	id          BIGSERIAL PRIMARY KEY,
	source      TEXT NOT NULL,
	chunk_index INT  NOT NULL,
	text        TEXT NOT NULL,
	embedding   vector(768),
	UNIQUE (source, chunk_index)
);

CREATE INDEX IF NOT EXISTS rag_chunks_emb_idx
	ON rag_chunks USING hnsw (embedding vector_cosine_ops);
`

func (s *Store) migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, schema)
	return err
}

// Upsert stores chunks and embeddings, replacing on (source, chunk_index) conflict.
func (s *Store) Upsert(ctx context.Context, source string, texts []string, idxs []int, vecs [][]float32) error {
	batch := &pgx.Batch{}
	for i, text := range texts {
		batch.Queue(`
			INSERT INTO rag_chunks (source, chunk_index, text, embedding)
			VALUES ($1, $2, $3, $4::vector)
			ON CONFLICT (source, chunk_index) DO UPDATE
				SET text = EXCLUDED.text, embedding = EXCLUDED.embedding`,
			source, idxs[i], text, vecLiteral(vecs[i]))
	}
	br := s.pool.SendBatch(ctx, batch)
	defer br.Close()
	for range texts {
		if _, err := br.Exec(); err != nil {
			return fmt.Errorf("store: upsert: %w", err)
		}
	}
	return nil
}

// Search returns the topK chunks closest to vec by cosine similarity.
func (s *Store) Search(ctx context.Context, vec []float32, topK int) ([]Result, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT source, chunk_index, text,
		       1 - (embedding <=> $1::vector) AS score
		FROM   rag_chunks
		ORDER  BY embedding <=> $1::vector
		LIMIT  $2`,
		vecLiteral(vec), topK)
	if err != nil {
		return nil, fmt.Errorf("store: search: %w", err)
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		var r Result
		if err := rows.Scan(&r.Source, &r.ChunkIndex, &r.Text, &r.Score); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListSources returns all distinct indexed source paths.
func (s *Store) ListSources(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT source FROM rag_chunks ORDER BY source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var src string
		rows.Scan(&src)
		out = append(out, src)
	}
	return out, rows.Err()
}

// DeleteSource removes all chunks for a source path.
func (s *Store) DeleteSource(ctx context.Context, source string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM rag_chunks WHERE source = $1`, source)
	return err
}

// vecLiteral converts []float32 to pgvector's '[a,b,c]' literal.
func vecLiteral(vec []float32) string {
	parts := make([]string, len(vec))
	for i, v := range vec {
		parts[i] = fmt.Sprintf("%f", v)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
