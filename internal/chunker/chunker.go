// Package chunker splits file content into overlapping text chunks for embedding.
// Chunk(path, content) []Chunk
// FormatChunk(c) string  — for use as RAG context block
// Line count: 85

package chunker

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Chunk is a slice of a source file with position metadata.
type Chunk struct {
	Source string
	Index  int
	Text   string
}

const (
	charSize    = 2048 // ~512 tokens
	charOverlap = 256
)

// skipExts are binary/generated file types to ignore.
var skipExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".ico": true,
	".pdf": true, ".zip": true, ".tar": true, ".gz": true, ".exe": true,
	".bin": true, ".so":  true, ".dylib": true, ".wasm": true,
	".lock": true, ".sum": true,
}

// Split splits content into overlapping windows.
// Returns nil for binary/unrecognised extensions.
func Split(path, content string) []Chunk {
	ext := strings.ToLower(filepath.Ext(path))
	if skipExts[ext] {
		return nil
	}
	content = strings.TrimSpace(content)
	if len(content) == 0 {
		return nil
	}
	return splitOverlap(path, content)
}

// splitOverlap splits on paragraph breaks, respecting charSize and charOverlap.
func splitOverlap(source, content string) []Chunk {
	paras := splitParas(content)
	var chunks []Chunk
	var buf strings.Builder
	idx := 0

	flush := func() {
		text := strings.TrimSpace(buf.String())
		if text != "" {
			chunks = append(chunks, Chunk{Source: source, Index: idx, Text: text})
			idx++
		}
		buf.Reset()
	}

	for _, p := range paras {
		if buf.Len()+len(p) > charSize {
			flush()
			// seed next chunk with tail of previous for overlap
			if len(chunks) > 0 {
				prev := chunks[len(chunks)-1].Text
				if len(prev) > charOverlap {
					buf.WriteString(prev[len(prev)-charOverlap:])
					buf.WriteString("\n\n")
				}
			}
		}
		buf.WriteString(p)
		buf.WriteString("\n\n")
	}
	flush()
	return chunks
}

func splitParas(content string) []string {
	raw := strings.Split(content, "\n\n")
	var out []string
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// further split oversized paragraphs on newlines
		if len(p) > charSize*2 {
			for _, line := range strings.Split(p, "\n") {
				if l := strings.TrimSpace(line); l != "" {
					out = append(out, l)
				}
			}
		} else {
			out = append(out, p)
		}
	}
	return out
}

// FormatChunk renders a chunk as a labelled context block.
func FormatChunk(c Chunk) string {
	return fmt.Sprintf("--- %s (chunk %d) ---\n%s", c.Source, c.Index, c.Text)
}
