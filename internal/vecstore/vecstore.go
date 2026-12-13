// Package vecstore stores normalized float32 embeddings in a flat,
// memory-mapped file. There is deliberately no ANN structure: for local
// corpora (up to a few million chunks) a SIMD brute-force scan is faster than
// HNSW once the index lives in RAM, and it is exact.
package vecstore

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"

	"github.com/viterin/vek/vek32"
)

const (
	magic     = "ALKALIV1"
	headerLen = 64
	dtypeF32  = 1
)

// Writer appends vectors to the flat file.
type Writer struct {
	f      *os.File
	dim    int
	offset int64
	mu     sync.Mutex
}

// OpenWriter opens or creates a vector file with the given dimension.
func OpenWriter(path string, dim int) (*Writer, error) {
	if dim <= 0 {
		return nil, fmt.Errorf("vecstore: invalid dim %d", dim)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.Size() == 0 {
		h := make([]byte, headerLen)
		copy(h, magic)
		binary.LittleEndian.PutUint32(h[8:12], uint32(dim))
		binary.LittleEndian.PutUint32(h[12:16], dtypeF32)
		if _, err := f.WriteAt(h, 0); err != nil {
			f.Close()
			return nil, err
		}
		return &Writer{f: f, dim: dim, offset: headerLen}, nil
	}
	if st.Size() < headerLen {
		f.Close()
		return nil, fmt.Errorf("vecstore: %s is truncated", path)
	}
	h := make([]byte, headerLen)
	if _, err := f.ReadAt(h, 0); err != nil {
		f.Close()
		return nil, err
	}
	if string(h[:8]) != magic {
		f.Close()
		return nil, fmt.Errorf("vecstore: %s has bad magic", path)
	}
	gotDim := int(binary.LittleEndian.Uint32(h[8:12]))
	if gotDim != dim {
		f.Close()
		return nil, fmt.Errorf("vecstore: dim %d in file, config wants %d", gotDim, dim)
	}
	// Keep vectors 64-byte aligned.
	off := st.Size()
	if rem := off % 64; rem != 0 {
		off += 64 - rem
	}
	return &Writer{f: f, dim: dim, offset: off}, nil
}

// Dim returns the vector width.
func (w *Writer) Dim() int { return w.dim }

// Offset is the current end of the vector data.
func (w *Writer) Offset() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.offset
}

// Append writes one vector and returns its byte offset. The vector must have
// Dim elements. It is normalized in place before writing, so callers may pass
// raw model output.
func (w *Writer) Append(v []float32) (int64, error) {
	if len(v) != w.dim {
		return 0, fmt.Errorf("vecstore: got %d values, want %d", len(v), w.dim)
	}
	Normalize(v)
	w.mu.Lock()
	defer w.mu.Unlock()
	buf := make([]byte, w.dim*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(x))
	}
	// Pad to 64 bytes so every vector starts aligned.
	pad := 0
	if rem := (w.offset + int64(len(buf))) % 64; rem != 0 {
		pad = 64 - int(rem)
	}
	full := make([]byte, len(buf)+pad)
	copy(full, buf)
	off := w.offset
	if _, err := w.f.WriteAt(full, off); err != nil {
		return 0, err
	}
	w.offset = off + int64(len(full))
	return off, nil
}

// Sync flushes writes to disk.
func (w *Writer) Sync() error { return w.f.Sync() }

// Close syncs and closes the file.
func (w *Writer) Close() error {
	if err := w.f.Sync(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

// Reader memory-maps the vector file for concurrent searching.
type Reader struct {
	f    *os.File
	data []byte
	dim  int
}

// OpenReader maps path read-only.
func OpenReader(path string, dim int) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.Size() < headerLen {
		f.Close()
		return nil, fmt.Errorf("vecstore: %s is empty", path)
	}
	data, err := mmap(f, int(st.Size()))
	if err != nil {
		f.Close()
		return nil, err
	}
	if string(data[:8]) != magic {
		munmap(data)
		f.Close()
		return nil, fmt.Errorf("vecstore: %s has bad magic", path)
	}
	gotDim := int(binary.LittleEndian.Uint32(data[8:12]))
	if gotDim != dim {
		munmap(data)
		f.Close()
		return nil, fmt.Errorf("vecstore: dim %d in file, config wants %d", gotDim, dim)
	}
	return &Reader{f: f, data: data, dim: dim}, nil
}

// Dim returns the vector width.
func (r *Reader) Dim() int { return r.dim }

// At returns the vector at byte offset off. The returned slice aliases the
// mapping and must not be modified.
func (r *Reader) At(off int64) ([]float32, error) {
	if off < headerLen {
		return nil, errors.New("vecstore: offset points into header")
	}
	end := off + int64(r.dim*4)
	if end > int64(len(r.data)) {
		return nil, fmt.Errorf("vecstore: offset %d out of range", off)
	}
	return unsafeF32(r.data[off:end]), nil
}

// Valid reports whether off addresses a complete vector in the mapping. A
// stale row or a truncated file must not panic a search.
func (r *Reader) Valid(off int64) bool {
	return off >= headerLen && off+int64(r.dim*4) <= int64(len(r.data))
}

// AtNoErr is At for the hot path; callers validate offsets when loading
// metadata.
func (r *Reader) AtNoErr(off int64) []float32 {
	return unsafeF32(r.data[off : off+int64(r.dim*4)])
}

// Close unmaps and closes the file.
func (r *Reader) Close() error {
	err := munmap(r.data)
	if cerr := r.f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Dot is the cosine similarity of two L2-normalized vectors.
func Dot(a, b []float32) float32 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	return vek32.Dot(a, b)
}

// DotFallback is the scalar reference implementation used by tests.
func DotFallback(a, b []float32) float32 {
	var s float32
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// Normalize scales v to unit L2 length in place. Zero and non-finite vectors
// become all zeros rather than NaN.
func Normalize(v []float32) {
	var sum float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			for i := range v {
				v[i] = 0
			}
			return
		}
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return
	}
	inv := float32(1 / math.Sqrt(sum))
	for i := range v {
		v[i] *= inv
	}
}

// Matryoshka truncates to dim and re-normalizes, as the model card requires.
func Matryoshka(v []float32, dim int) []float32 {
	if dim <= 0 || dim > len(v) {
		return v
	}
	out := append([]float32(nil), v[:dim]...)
	Normalize(out)
	return out
}
