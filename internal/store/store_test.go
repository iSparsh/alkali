package store

import (
	"path/filepath"
	"testing"
)

func TestStoreLifecycle(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	f := &File{
		Path: "/tmp/a.txt", Size: 10, MtimeNS: 123, Ext: ".txt", Kind: KindText,
		Title: "a", IndexedAt: 1, ChunkCount: 0, Status: "ok",
		Plan: "full_text", Reason: "plain text",
	}
	id, err := db.UpsertFile(f)
	if err != nil {
		t.Fatal(err)
	}
	c1, err := db.InsertChunk(&Chunk{FileID: id, Modality: "text", Ordinal: 0, Text: "hello", VecOff: 64})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertChunk(&Chunk{FileID: id, Modality: "text", Ordinal: 1, Text: "world", VecOff: 3136}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutChunkHash("t:abc", 64, c1); err != nil {
		t.Fatal(err)
	}
	f.ChunkCount = 2
	if _, err := db.UpsertFile(f); err != nil {
		t.Fatal(err)
	}
	off, _, ok, err := db.LookupChunkHash("t:abc")
	if err != nil || !ok || off != 64 {
		t.Fatalf("lookup = %d %v %v", off, ok, err)
	}

	got, err := db.FileByPath("/tmp/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Plan != "full_text" || got.Reason != "plain text" {
		t.Fatalf("file = %+v", got)
	}
	chunks, err := db.ChunksForFile(id, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[0].Text != "hello" {
		t.Fatalf("chunks = %+v", chunks)
	}
	all, err := db.LoadChunks()
	if err != nil || len(all) != 2 {
		t.Fatalf("load chunks = %d %v", len(all), err)
	}
	files, err := db.LoadFiles()
	if err != nil || len(files) != 1 {
		t.Fatalf("load files = %d %v", len(files), err)
	}
	st, err := db.Stats("")
	if err != nil {
		t.Fatal(err)
	}
	if st.Files != 1 || st.Chunks != 2 || st.UniqueVectors != 2 || st.Plans["full_text"] != 1 {
		t.Fatalf("stats = %+v", st)
	}

	if err := db.DeleteFile("/tmp/a.txt"); err != nil {
		t.Fatal(err)
	}
	all, _ = db.LoadChunks()
	if len(all) != 0 {
		t.Fatalf("chunks survived delete: %d", len(all))
	}
}

func TestMeta(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SetMeta("model", "x"); err != nil {
		t.Fatal(err)
	}
	v, err := db.GetMeta("model")
	if err != nil || v != "x" {
		t.Fatalf("meta = %q %v", v, err)
	}
}
