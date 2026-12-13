package vecstore

import (
	"math"
	"path/filepath"
	"testing"
)

func TestWriteReadDot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vectors.bin")
	w, err := OpenWriter(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	v1 := []float32{3, 0, 0, 4} // normalizes to .6,0,0,.8
	v2 := []float32{0, 1, 0, 0}
	o1, err := w.Append(v1)
	if err != nil {
		t.Fatal(err)
	}
	o2, err := w.Append(v2)
	if err != nil {
		t.Fatal(err)
	}
	if b := w.Offset(); b <= o2 {
		t.Fatalf("offset %d not past second vector %d", b, o2)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := OpenReader(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	a, err := r.At(o1)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(float64(a[0])-0.6) > 1e-6 || math.Abs(float64(a[3])-0.8) > 1e-6 {
		t.Fatalf("v1 = %v", a)
	}
	d := Dot(a, r.AtNoErr(o2))
	if math.Abs(float64(d)) > 1e-6 {
		t.Fatalf("dot = %f, want 0", d)
	}
	if got := DotFallback(a, a); math.Abs(float64(got)-1) > 1e-6 {
		t.Fatalf("self dot = %f", got)
	}
	if got := Dot(a, a); math.Abs(float64(got)-1) > 1e-6 {
		t.Fatalf("simd self dot = %f", got)
	}
}

func TestDimMismatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vectors.bin")
	w, err := OpenWriter(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	w.Append([]float32{1, 0, 0, 0})
	w.Close()
	if _, err := OpenWriter(path, 8); err == nil {
		t.Fatal("expected dim mismatch")
	}
	if _, err := OpenReader(path, 8); err == nil {
		t.Fatal("expected reader dim mismatch")
	}
}

func TestMatryoshka(t *testing.T) {
	v := []float32{3, 4, 100, 100}
	out := Matryoshka(v, 2)
	if len(out) != 2 {
		t.Fatalf("len = %d", len(out))
	}
	if math.Abs(float64(out[0])-0.6) > 1e-6 || math.Abs(float64(out[1])-0.8) > 1e-6 {
		t.Fatalf("out = %v", out)
	}
}

func TestNormalizeZerosNaN(t *testing.T) {
	v := []float32{0, 0, 0}
	Normalize(v)
	if v[0] != 0 {
		t.Fatal("zero vector changed")
	}
	v = []float32{float32(math.NaN()), 1, 2}
	Normalize(v)
	if v[0] != 0 || v[1] != 0 || v[2] != 0 {
		t.Fatalf("NaN vector = %v", v)
	}
}

func BenchmarkDot768(b *testing.B) {
	a := make([]float32, 768)
	c := make([]float32, 768)
	for i := range a {
		a[i] = float32(i%7) / 7
		c[i] = float32(i%5) / 5
	}
	Normalize(a)
	Normalize(c)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Dot(a, c)
	}
}
