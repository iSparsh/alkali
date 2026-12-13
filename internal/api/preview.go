package api

import (
	"time"

	"github.com/sparsh/alkali/internal/store"
)

type previewResponse struct {
	File   fileView    `json:"file"`
	Chunks []chunkView `json:"chunks"`
}

type fileView struct {
	Path       string     `json:"path"`
	Title      string     `json:"title"`
	Kind       store.Kind `json:"kind"`
	Ext        string     `json:"ext"`
	Size       int64      `json:"size"`
	Mtime      time.Time  `json:"mtime"`
	IndexedAt  time.Time  `json:"indexed_at"`
	Status     string     `json:"status"`
	Plan       string     `json:"plan"`
	Reason     string     `json:"reason"`
	ChunkCount int        `json:"chunk_count"`
	ExifTime   *time.Time `json:"exif_time,omitempty"`
}

type chunkView struct {
	ID       int64  `json:"id"`
	Modality string `json:"modality"`
	Ordinal  int    `json:"ordinal"`
	Page     int    `json:"page,omitempty"`
	StartMS  int64  `json:"start_ms,omitempty"`
	EndMS    int64  `json:"end_ms,omitempty"`
	Text     string `json:"text,omitempty"`
}

func fileViewFromStore(f *store.File) fileView {
	v := fileView{
		Path: f.Path, Title: f.Title, Kind: f.Kind, Ext: f.Ext, Size: f.Size,
		Mtime: time.Unix(0, f.MtimeNS), IndexedAt: time.Unix(f.IndexedAt, 0),
		Status: f.Status, Plan: f.Plan, Reason: f.Reason, ChunkCount: f.ChunkCount,
	}
	if f.ExifTimeNS > 0 {
		t := time.Unix(0, f.ExifTimeNS)
		v.ExifTime = &t
	}
	return v
}

func chunkViews(chunks []store.Chunk) []chunkView {
	out := make([]chunkView, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, chunkView{
			ID: c.ID, Modality: c.Modality, Ordinal: c.Ordinal,
			Page: c.Page, StartMS: c.StartMS, EndMS: c.EndMS, Text: c.Text,
		})
	}
	return out
}
