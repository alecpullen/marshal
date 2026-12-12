package db

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// Chunk is one embeddable unit of a file.
type Chunk struct {
	FilePath   string
	FileHash   string
	Kind       string // "code" | "doc"
	SymbolName string
	StartLine  int
	EndLine    int
	Content    string
	TokenCount int
}

// VectorRow is one chunk's vector plus enough to render a retrieval hit.
type VectorRow struct {
	ChunkID   int64
	FilePath  string
	StartLine int
	EndLine   int
	Content   string
	Vector    []float32
}

// encodeVector serializes a float32 slice as little-endian bytes.
func encodeVector(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
	}
	return b
}

// decodeVector reverses encodeVector and validates the result length.
func decodeVector(b []byte, dims int) ([]float32, error) {
	if len(b)%4 != 0 {
		return nil, fmt.Errorf("vector blob length %d is not a multiple of 4", len(b))
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	if dims > 0 && len(v) != dims {
		return nil, fmt.Errorf("vector length mismatch: got %d, want %d", len(v), dims)
	}
	return v, nil
}

// ReplaceFileChunks replaces a file's chunk rows and their lexical index
// entries, in one transaction. It writes no vectors: the derived search text
// is computed here, from the chunk content. Per-project locked.
func (db *DB) ReplaceFileChunks(projectID int64, filePath, fileHash string, chunks []Chunk) error {
	unlock := db.locks.Lock(projectID)
	defer unlock()

	tx, err := db.sqlDB.Begin()
	if err != nil {
		return fmt.Errorf("begin replace chunks: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM chunks WHERE project_id = ? AND file_path = ?`, projectID, filePath); err != nil {
		return fmt.Errorf("delete file chunks: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, c := range chunks {
		res, err := tx.Exec(
			`INSERT INTO chunks (project_id, file_path, file_hash, kind, symbol_name, start_line, end_line, content, token_count, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, filePath, fileHash, c.Kind, c.SymbolName, c.StartLine, c.EndLine, c.Content, c.TokenCount, now)
		if err != nil {
			return fmt.Errorf("insert chunk: %w", err)
		}
		chunkID, err := res.LastInsertId()
		if err != nil {
			return fmt.Errorf("chunk id: %w", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO chunk_fts(rowid, search_text) VALUES (?, ?)`,
			chunkID, deriveSearchText(c.Content)); err != nil {
			return fmt.Errorf("insert chunk_fts row: %w", err)
		}
	}
	return tx.Commit()
}

// ReplaceFileChunksWithVectors replaces a file's chunk rows, their lexical
// index entries and their vectors in one transaction, and returns the ids the
// chunk rows were given. ids[i] holds chunks[i]'s id and vectors[i] its vector.
//
// It is the atomic form of ReplaceFileChunks followed by SetVectors. That pair
// leaves a window in which a file's chunks are visible but carry no vectors,
// which ChunkGeneration cannot see: a reader that loads its rows inside the
// window caches the file as vectorless and the fast path will not reload it,
// because writing vectors does not move the chunk generation. A caller that
// holds a file's vectors at chunk-write time should use this instead. Per-project
// locked.
func (db *DB) ReplaceFileChunksWithVectors(projectID int64, filePath, fileHash, model string, chunks []Chunk, vectors [][]float32) ([]int64, error) {
	if len(chunks) != len(vectors) {
		return nil, fmt.Errorf("replace chunks with vectors: %d chunks but %d vectors", len(chunks), len(vectors))
	}
	unlock := db.locks.Lock(projectID)
	defer unlock()

	tx, err := db.sqlDB.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin replace chunks: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM chunks WHERE project_id = ? AND file_path = ?`, projectID, filePath); err != nil {
		return nil, fmt.Errorf("delete file chunks: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	ids := make([]int64, len(chunks))
	for i, c := range chunks {
		res, err := tx.Exec(
			`INSERT INTO chunks (project_id, file_path, file_hash, kind, symbol_name, start_line, end_line, content, token_count, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, filePath, fileHash, c.Kind, c.SymbolName, c.StartLine, c.EndLine, c.Content, c.TokenCount, now)
		if err != nil {
			return nil, fmt.Errorf("insert chunk: %w", err)
		}
		chunkID, err := res.LastInsertId()
		if err != nil {
			return nil, fmt.Errorf("chunk id: %w", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO chunk_fts(rowid, search_text) VALUES (?, ?)`,
			chunkID, deriveSearchText(c.Content)); err != nil {
			return nil, fmt.Errorf("insert chunk_fts row: %w", err)
		}
		if _, err := tx.Exec(
			`INSERT INTO embeddings (chunk_id, model, dim, vector) VALUES (?, ?, ?, ?)`,
			chunkID, model, len(vectors[i]), encodeVector(vectors[i])); err != nil {
			return nil, fmt.Errorf("insert vector for chunk %d: %w", chunkID, err)
		}
		ids[i] = chunkID
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit replace chunks: %w", err)
	}
	return ids, nil
}

// DeleteFileChunks removes a file's chunks (embeddings cascade).
func (db *DB) DeleteFileChunks(projectID int64, filePath string) error {
	unlock := db.locks.Lock(projectID)
	defer unlock()
	if _, err := db.sqlDB.Exec(`DELETE FROM chunks WHERE project_id = ? AND file_path = ?`, projectID, filePath); err != nil {
		return fmt.Errorf("delete file chunks: %w", err)
	}
	return nil
}

// ChunkFileState is a file's stored chunk state: the hash its chunks were
// written from, and the model of the vectors written for it.
type ChunkFileState struct {
	FileHash string
	Model    string // empty when the file has no vectors
}

// ChunkFileStates returns each file's chunk hash and vector model. A file with
// chunks but no vectors appears with an empty Model. Unlike the join this
// replaces, it sees a file that has chunks but no vectors.
func (db *DB) ChunkFileStates(projectID int64) (map[string]ChunkFileState, error) {
	rows, err := db.sqlDB.Query(
		`SELECT c.file_path,
		        MAX(c.file_hash),
		        CASE WHEN COUNT(e.chunk_id) = COUNT(*) THEN MAX(e.model) ELSE '' END
		   FROM chunks c LEFT JOIN embeddings e ON e.chunk_id = c.id
		  WHERE c.project_id = ?
		  GROUP BY c.file_path`, projectID)
	if err != nil {
		return nil, fmt.Errorf("query chunk file states: %w", err)
	}
	defer rows.Close()
	out := map[string]ChunkFileState{}
	for rows.Next() {
		var path string
		var st ChunkFileState
		if err := rows.Scan(&path, &st.FileHash, &st.Model); err != nil {
			return nil, fmt.Errorf("scan chunk file state: %w", err)
		}
		out[path] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate chunk file states: %w", err)
	}
	return out, nil
}

// ChunkRow is a stored chunk row with its id, for the vector phase.
type ChunkRow struct {
	ID      int64
	Content string
}

// FileChunkRows returns a file's stored chunk rows, in id order.
func (db *DB) FileChunkRows(projectID int64, filePath string) ([]ChunkRow, error) {
	rows, err := db.sqlDB.Query(
		`SELECT id, content FROM chunks WHERE project_id = ? AND file_path = ? ORDER BY id`,
		projectID, filePath)
	if err != nil {
		return nil, fmt.Errorf("query file chunk rows: %w", err)
	}
	defer rows.Close()
	var out []ChunkRow
	for rows.Next() {
		var r ChunkRow
		if err := rows.Scan(&r.ID, &r.Content); err != nil {
			return nil, fmt.Errorf("scan file chunk row: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate file chunk rows: %w", err)
	}
	return out, nil
}

// SetVectors writes vector rows for the given chunk ids, replacing any rows
// already stored for them. ids and vectors are parallel: ids[i] receives
// vectors[i].
func (db *DB) SetVectors(projectID int64, model string, ids []int64, vectors [][]float32) error {
	if len(ids) != len(vectors) {
		return fmt.Errorf("set vectors: %d ids but %d vectors", len(ids), len(vectors))
	}
	unlock := db.locks.Lock(projectID)
	defer unlock()

	tx, err := db.sqlDB.Begin()
	if err != nil {
		return fmt.Errorf("begin set vectors: %w", err)
	}
	defer tx.Rollback()

	for i, id := range ids {
		if _, err := tx.Exec(`DELETE FROM embeddings WHERE chunk_id = ?`, id); err != nil {
			return fmt.Errorf("delete vector for chunk %d: %w", id, err)
		}
		if _, err := tx.Exec(
			`INSERT INTO embeddings (chunk_id, model, dim, vector) VALUES (?, ?, ?, ?)`,
			id, model, len(vectors[i]), encodeVector(vectors[i])); err != nil {
			return fmt.Errorf("insert vector for chunk %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// CountModelVectors returns the number of vectors a project holds for a model.
// Zero means semantic search has nothing to search.
func (db *DB) CountModelVectors(projectID int64, model string) (int, error) {
	return db.countRows(
		`SELECT COUNT(*) FROM embeddings e JOIN chunks c ON c.id = e.chunk_id
		  WHERE c.project_id = ? AND e.model = ?`, projectID, model)
}

// LoadVectors returns all chunk vectors for a project+model (read path).
func (db *DB) LoadVectors(projectID int64, model string) ([]VectorRow, error) {
	rows, err := db.sqlDB.Query(
		`SELECT c.id, c.file_path, c.start_line, c.end_line, c.content, e.vector, e.dim
		   FROM chunks c JOIN embeddings e ON e.chunk_id = c.id
		  WHERE c.project_id = ? AND e.model = ?`, projectID, model)
	if err != nil {
		return nil, fmt.Errorf("load vectors: %w", err)
	}
	defer rows.Close()
	var out []VectorRow
	for rows.Next() {
		var r VectorRow
		var blob []byte
		var dims int
		if err := rows.Scan(&r.ChunkID, &r.FilePath, &r.StartLine, &r.EndLine, &r.Content, &blob, &dims); err != nil {
			return nil, err
		}
		vec, err := decodeVector(blob, dims)
		if err != nil {
			return nil, fmt.Errorf("load vectors: %w", err)
		}
		r.Vector = vec
		out = append(out, r)
	}
	return out, rows.Err()
}

// LoadVectorsSince returns chunk vectors with chunk id > sinceChunkID for a
// project+model. Used for incremental cache updates.
//
// Invariant: changed files always get new chunk IDs greater than the previous
// maximum. This holds because the chunks table defines id as an AUTOINCREMENT
// primary key (see internal/db/migrations.go), so ReplaceFileChunks's delete+
// re-insert always yields monotonically increasing IDs.
//
// Note: the embeddings table has PRIMARY KEY (chunk_id), so in practice a
// project currently stores embeddings for exactly one model at a time. The
// model parameter here is future-proofing and should match the active embedder.
func (db *DB) LoadVectorsSince(projectID int64, model string, sinceChunkID int64) ([]VectorRow, error) {
	rows, err := db.sqlDB.Query(
		`SELECT c.id, c.file_path, c.start_line, c.end_line, c.content, e.vector, e.dim
		   FROM chunks c JOIN embeddings e ON e.chunk_id = c.id
		  WHERE c.project_id = ? AND e.model = ? AND c.id > ?`, projectID, model, sinceChunkID)
	if err != nil {
		return nil, fmt.Errorf("load vectors since: %w", err)
	}
	defer rows.Close()
	var out []VectorRow
	for rows.Next() {
		var r VectorRow
		var blob []byte
		var dims int
		if err := rows.Scan(&r.ChunkID, &r.FilePath, &r.StartLine, &r.EndLine, &r.Content, &blob, &dims); err != nil {
			return nil, err
		}
		vec, err := decodeVector(blob, dims)
		if err != nil {
			return nil, fmt.Errorf("load vectors since: %w", err)
		}
		r.Vector = vec
		out = append(out, r)
	}
	return out, rows.Err()
}

// CurrentChunkFiles returns the set of file paths that currently have chunks
// for a project+model. Used during incremental cache updates to identify
// cache entries for files whose chunks were deleted.
//
// Note: the embeddings table has PRIMARY KEY (chunk_id), so in practice a
// project currently stores embeddings for exactly one model at a time.
func (db *DB) CurrentChunkFiles(projectID int64, model string) (map[string]bool, error) {
	rows, err := db.sqlDB.Query(
		`SELECT DISTINCT c.file_path
		   FROM chunks c JOIN embeddings e ON e.chunk_id = c.id
		  WHERE c.project_id = ? AND e.model = ?`, projectID, model)
	if err != nil {
		return nil, fmt.Errorf("current chunk files: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out[path] = true
	}
	return out, rows.Err()
}

// ChunkGeneration returns (row count, max chunk id) for a project — a cheap
// signal a reader caches on to detect index changes.
func (db *DB) ChunkGeneration(projectID int64) (int, int64, error) {
	var count int
	var maxID sql.NullInt64
	err := db.sqlDB.QueryRow(
		`SELECT COUNT(*), MAX(id) FROM chunks WHERE project_id = ?`, projectID).Scan(&count, &maxID)
	if err != nil {
		return 0, 0, fmt.Errorf("chunk generation: %w", err)
	}
	return count, maxID.Int64, nil
}
