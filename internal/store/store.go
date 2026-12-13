// Package store persists file and chunk metadata in SQLite. Vectors live in
// the flat file managed by vecstore; rows here hold their byte offsets.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// Kind is a coarse content class used for filtering and query hints.
type Kind string

const (
	KindText  Kind = "text"
	KindCode  Kind = "code"
	KindPDF   Kind = "pdf"
	KindDoc   Kind = "doc"
	KindSheet Kind = "sheet"
	KindSlide Kind = "slide"
	KindImage Kind = "image"
	KindAudio Kind = "audio"
	KindVideo Kind = "video"
	KindOther Kind = "other"
)

// File is one indexed filesystem object.
type File struct {
	ID         int64
	Path       string
	Size       int64
	MtimeNS    int64
	Ext        string
	Kind       Kind
	Title      string
	IndexedAt  int64
	ChunkCount int
	Status     string
	Error      string
	Plan       string
	Reason     string
	ExtractMS  int64
	EmbedMS    int64
	Reused     int
	ExifTimeNS int64
}

// Chunk points at one vector and the location it came from.
type Chunk struct {
	ID       int64
	FileID   int64
	Modality string
	Ordinal  int
	Page     int
	StartMS  int64
	EndMS    int64
	Text     string
	VecOff   int64
}

// ChunkMeta is Chunk without the (potentially large) text, for the hot scan.
type ChunkMeta struct {
	ID       int64
	FileID   int64
	Modality string
	Page     int
	StartMS  int64
	EndMS    int64
	VecOff   int64
}

// DB wraps the SQLite metadata store.
type DB struct {
	sql *sql.DB
}

// Open opens and migrates the database.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	dsn := path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite is a single-writer store; one connection avoids lock churn.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{sql: db}, nil
}

func migrate(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS files (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			path TEXT NOT NULL UNIQUE,
			size INTEGER NOT NULL,
			mtime_ns INTEGER NOT NULL,
			ext TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'other',
			title TEXT NOT NULL DEFAULT '',
			indexed_at INTEGER NOT NULL DEFAULT 0,
			chunk_count INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'ok',
			error TEXT NOT NULL DEFAULT '',
			plan TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			extract_ms INTEGER NOT NULL DEFAULT 0,
			embed_ms INTEGER NOT NULL DEFAULT 0,
			reused INTEGER NOT NULL DEFAULT 0,
			exif_time_ns INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS files_mtime ON files(mtime_ns)`,
		`CREATE INDEX IF NOT EXISTS files_kind ON files(kind)`,
		`CREATE TABLE IF NOT EXISTS chunks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
			modality TEXT NOT NULL,
			ordinal INTEGER NOT NULL DEFAULT 0,
			page INTEGER NOT NULL DEFAULT 0,
			start_ms INTEGER NOT NULL DEFAULT 0,
			end_ms INTEGER NOT NULL DEFAULT 0,
			text TEXT NOT NULL DEFAULT '',
			vec_off INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS chunks_file ON chunks(file_id)`,
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS chunk_hashes (
			hash TEXT PRIMARY KEY,
			vec_off INTEGER NOT NULL,
			chunk_id INTEGER NOT NULL DEFAULT 0
		)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// Existing databases from before decisions were recorded.
	for _, col := range []struct{ name, def string }{
		{"plan", "TEXT NOT NULL DEFAULT ''"},
		{"reason", "TEXT NOT NULL DEFAULT ''"},
		{"extract_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"embed_ms", "INTEGER NOT NULL DEFAULT 0"},
		{"reused", "INTEGER NOT NULL DEFAULT 0"},
		{"exif_time_ns", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if err := ensureColumn(db, "files", col.name, col.def); err != nil {
			return err
		}
	}
	return nil
}

func ensureColumn(db *sql.DB, table, name, def string) error {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid int
		var col, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &col, &typ, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if col == name {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + name + ` ` + def)
	return err
}

// Close closes the database.
func (d *DB) Close() error { return d.sql.Close() }

// Begin starts a transaction on the single connection. Store methods all use
// that connection, so they participate in it.
func (d *DB) Begin() error {
	_, err := d.sql.Exec(`BEGIN`)
	return err
}

// Commit commits the current transaction.
func (d *DB) Commit() error {
	_, err := d.sql.Exec(`COMMIT`)
	return err
}

// Rollback aborts the current transaction.
func (d *DB) Rollback() error {
	_, err := d.sql.Exec(`ROLLBACK`)
	return err
}

// SQL exposes the handle for tests and maintenance.
func (d *DB) SQL() *sql.DB { return d.sql }

// FileByPath returns a file row, or nil when absent.
func (d *DB) FileByPath(path string) (*File, error) {
	row := d.sql.QueryRow(`SELECT id,path,size,mtime_ns,ext,kind,title,indexed_at,chunk_count,status,error,plan,reason,extract_ms,embed_ms,reused,exif_time_ns FROM files WHERE path=?`, path)
	var f File
	err := row.Scan(&f.ID, &f.Path, &f.Size, &f.MtimeNS, &f.Ext, &f.Kind, &f.Title, &f.IndexedAt, &f.ChunkCount, &f.Status, &f.Error,
		&f.Plan, &f.Reason, &f.ExtractMS, &f.EmbedMS, &f.Reused, &f.ExifTimeNS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// UpsertFile inserts or updates the file row and returns its id. Existing
// chunks are deleted so the file can be replaced atomically.
func (d *DB) UpsertFile(f *File) (int64, error) {
	var id int64
	err := d.sql.QueryRow(`SELECT id FROM files WHERE path=?`, f.Path).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if errors.Is(err, sql.ErrNoRows) {
		res, err := d.sql.Exec(`INSERT INTO files(path,size,mtime_ns,ext,kind,title,indexed_at,chunk_count,status,error,plan,reason,extract_ms,embed_ms,reused,exif_time_ns)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			f.Path, f.Size, f.MtimeNS, f.Ext, f.Kind, f.Title, f.IndexedAt, f.ChunkCount, f.Status, f.Error,
			f.Plan, f.Reason, f.ExtractMS, f.EmbedMS, f.Reused, f.ExifTimeNS)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err = d.sql.Exec(`UPDATE files SET size=?,mtime_ns=?,ext=?,kind=?,title=?,indexed_at=?,chunk_count=?,status=?,error=?,plan=?,reason=?,extract_ms=?,embed_ms=?,reused=?,exif_time_ns=? WHERE id=?`,
		f.Size, f.MtimeNS, f.Ext, f.Kind, f.Title, f.IndexedAt, f.ChunkCount, f.Status, f.Error,
		f.Plan, f.Reason, f.ExtractMS, f.EmbedMS, f.Reused, f.ExifTimeNS, id)
	return id, err
}

// DeleteFileChunks removes all chunk rows for a file. Vector bytes stay in the
// flat file until compaction.
func (d *DB) DeleteFileChunks(fileID int64) error {
	_, err := d.sql.Exec(`DELETE FROM chunks WHERE file_id=?`, fileID)
	return err
}

// InsertChunk adds a chunk row and returns its id.
func (d *DB) InsertChunk(c *Chunk) (int64, error) {
	res, err := d.sql.Exec(`INSERT INTO chunks(file_id,modality,ordinal,page,start_ms,end_ms,text,vec_off)
		VALUES(?,?,?,?,?,?,?,?)`,
		c.FileID, c.Modality, c.Ordinal, c.Page, c.StartMS, c.EndMS, c.Text, c.VecOff)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LookupChunkHash returns an existing vector for identical content.
func (d *DB) LookupChunkHash(hash string) (vecOff int64, chunkID int64, ok bool, err error) {
	row := d.sql.QueryRow(`SELECT vec_off,chunk_id FROM chunk_hashes WHERE hash=?`, hash)
	err = row.Scan(&vecOff, &chunkID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	return vecOff, chunkID, true, nil
}

// PutChunkHash records a vector for a normalized content hash.
func (d *DB) PutChunkHash(hash string, vecOff, chunkID int64) error {
	_, err := d.sql.Exec(`INSERT INTO chunk_hashes(hash,vec_off,chunk_id) VALUES(?,?,?)
		ON CONFLICT(hash) DO NOTHING`, hash, vecOff, chunkID)
	return err
}

// ChunkHashCount is the number of unique embedded chunks.
func (d *DB) ChunkHashCount() (int64, error) {
	var n int64
	err := d.sql.QueryRow(`SELECT count(*) FROM chunk_hashes`).Scan(&n)
	return n, err
}

// DeleteFile removes a file and its chunks.
func (d *DB) DeleteFile(path string) error {
	_, err := d.sql.Exec(`DELETE FROM files WHERE path=?`, path)
	return err
}

// DeleteKind removes every file of a kind (used when code indexing is off).
func (d *DB) DeleteKind(kind Kind) (int64, error) {
	res, err := d.sql.Exec(`DELETE FROM files WHERE kind=?`, kind)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// MarkError records a file that could not be indexed.
func (d *DB) MarkError(path string, size int64, mtimeNS int64, ext string, kind Kind, title, msg string) error {
	f := &File{Path: path, Size: size, MtimeNS: mtimeNS, Ext: ext, Kind: kind, Title: title,
		IndexedAt: time.Now().Unix(), Status: "error", Error: msg}
	_, err := d.UpsertFile(f)
	return err
}

// FileState is the minimal information needed for incremental checks.
type FileState struct {
	ID      int64
	Path    string
	Size    int64
	MtimeNS int64
	Status  string
	Kind    Kind
}

// FileStates returns every indexed path.
func (d *DB) FileStates() (map[string]FileState, error) {
	rows, err := d.sql.Query(`SELECT id,path,size,mtime_ns,status,kind FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]FileState, 4096)
	for rows.Next() {
		var s FileState
		if err := rows.Scan(&s.ID, &s.Path, &s.Size, &s.MtimeNS, &s.Status, &s.Kind); err != nil {
			return nil, err
		}
		out[s.Path] = s
	}
	return out, rows.Err()
}

// LoadFiles returns all file rows keyed by id.
func (d *DB) LoadFiles() (map[int64]*File, error) {
	rows, err := d.sql.Query(`SELECT id,path,size,mtime_ns,ext,kind,title,indexed_at,chunk_count,status,error,plan,reason,extract_ms,embed_ms,reused,exif_time_ns FROM files`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]*File, 4096)
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.Path, &f.Size, &f.MtimeNS, &f.Ext, &f.Kind, &f.Title, &f.IndexedAt, &f.ChunkCount, &f.Status, &f.Error,
			&f.Plan, &f.Reason, &f.ExtractMS, &f.EmbedMS, &f.Reused, &f.ExifTimeNS); err != nil {
			return nil, err
		}
		cp := f
		out[f.ID] = &cp
	}
	return out, rows.Err()
}

// LoadChunks returns every chunk's scan metadata.
func (d *DB) LoadChunks() ([]ChunkMeta, error) {
	rows, err := d.sql.Query(`SELECT id,file_id,modality,page,start_ms,end_ms,vec_off FROM chunks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChunkMeta, 0, 4096)
	for rows.Next() {
		var c ChunkMeta
		if err := rows.Scan(&c.ID, &c.FileID, &c.Modality, &c.Page, &c.StartMS, &c.EndMS, &c.VecOff); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChunkByID returns a chunk including its text.
func (d *DB) ChunkByID(id int64) (*Chunk, error) {
	row := d.sql.QueryRow(`SELECT id,file_id,modality,ordinal,page,start_ms,end_ms,text,vec_off FROM chunks WHERE id=?`, id)
	var c Chunk
	err := row.Scan(&c.ID, &c.FileID, &c.Modality, &c.Ordinal, &c.Page, &c.StartMS, &c.EndMS, &c.Text, &c.VecOff)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// FirstChunk returns a text chunk when possible, for snippets on files that
// matched only the keyword or filename channel.
func (d *DB) FirstChunk(fileID int64) (*Chunk, error) {
	row := d.sql.QueryRow(`SELECT id,file_id,modality,ordinal,page,start_ms,end_ms,text,vec_off
		FROM chunks WHERE file_id=?
		ORDER BY CASE modality WHEN 'text' THEN 0 ELSE 1 END, ordinal LIMIT 1`, fileID)
	var c Chunk
	err := row.Scan(&c.ID, &c.FileID, &c.Modality, &c.Ordinal, &c.Page, &c.StartMS, &c.EndMS, &c.Text, &c.VecOff)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ChunksForFile returns a file's chunks in order, with text.
func (d *DB) ChunksForFile(fileID int64, limit int) ([]Chunk, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.sql.Query(`SELECT id,file_id,modality,ordinal,page,start_ms,end_ms,text,vec_off
		FROM chunks WHERE file_id=? ORDER BY ordinal LIMIT ?`, fileID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.ID, &c.FileID, &c.Modality, &c.Ordinal, &c.Page, &c.StartMS, &c.EndMS, &c.Text, &c.VecOff); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Stats summarizes the index.
type Stats struct {
	Files         int64            `json:"files"`
	Chunks        int64            `json:"chunks"`
	Indexed       int64            `json:"indexed"`
	Errors        int64            `json:"errors"`
	Bytes         int64            `json:"bytes"`
	Kinds         map[string]int64 `json:"kinds"`
	Plans         map[string]int64 `json:"plans"`
	UniqueVectors int64            `json:"unique_vectors"`
	ReusedChunks  int64            `json:"reused_chunks"`
	VectorSize    int64            `json:"vector_size"`
	DBBytes       int64            `json:"db_bytes"`
}

// ExtCounts returns indexed file counts by extension.
func (d *DB) ExtCounts() (map[string]int64, error) {
	rows, err := d.sql.Query(`SELECT ext,count(*) FROM files GROUP BY ext`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var ext string
		var n int64
		if err := rows.Scan(&ext, &n); err != nil {
			return nil, err
		}
		out[ext] = n
	}
	return out, rows.Err()
}

// Stats computes counts.
func (d *DB) Stats(vectorPath string) (*Stats, error) {
	s := &Stats{Kinds: map[string]int64{}, Plans: map[string]int64{}}
	if err := d.sql.QueryRow(`SELECT count(*), coalesce(sum(size),0) FROM files`).Scan(&s.Files, &s.Bytes); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM chunks`).Scan(&s.Chunks); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(DISTINCT vec_off) FROM chunks`).Scan(&s.UniqueVectors); err != nil {
		return nil, err
	}
	s.ReusedChunks = s.Chunks - s.UniqueVectors
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='ok' AND chunk_count>0`).Scan(&s.Indexed); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='error'`).Scan(&s.Errors); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='ok' AND chunk_count>0`).Scan(&s.Indexed); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='error'`).Scan(&s.Errors); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='ok' AND chunk_count>0`).Scan(&s.Indexed); err != nil {
		return nil, err
	}
	if err := d.sql.QueryRow(`SELECT count(*) FROM files WHERE status='error'`).Scan(&s.Errors); err != nil {
		return nil, err
	}
	rows, err := d.sql.Query(`SELECT kind,count(*) FROM files GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		s.Kinds[k] = n
	}
	rows.Close()
	prows, err := d.sql.Query(`SELECT plan,count(*) FROM files WHERE plan<>'' GROUP BY plan`)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var k string
		var n int64
		if err := prows.Scan(&k, &n); err != nil {
			return nil, err
		}
		s.Plans[k] = n
	}
	if vectorPath != "" {
		if st, err := os.Stat(vectorPath); err == nil {
			s.VectorSize = st.Size()
		}
	}
	if st, err := os.Stat(d.path()); err == nil {
		s.DBBytes = st.Size()
	}
	return s, prows.Err()
}

func (d *DB) path() string {
	var p string
	_ = d.sql.QueryRow(`PRAGMA database_list`).Scan(new(int), new(string), &p)
	return p
}

// GetMeta reads a key from the meta table.
func (d *DB) GetMeta(key string) (string, error) {
	var v string
	err := d.sql.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetMeta writes a key to the meta table.
func (d *DB) SetMeta(key, value string) error {
	_, err := d.sql.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// Reset deletes every file and chunk row. Vectors are compacted separately.
func (d *DB) Reset() error {
	if _, err := d.sql.Exec(`DELETE FROM chunks`); err != nil {
		return err
	}
	if _, err := d.sql.Exec(`DELETE FROM chunk_hashes`); err != nil {
		return err
	}
	_, err := d.sql.Exec(`DELETE FROM files`)
	return err
}

// Vacuum reclaims space after large deletions.
func (d *DB) Vacuum() error {
	_, err := d.sql.Exec(`VACUUM`)
	return err
}
