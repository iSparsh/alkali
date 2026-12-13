package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sparsh/alkali/internal/index"
)

func TestChooseRootsFromEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ALKALI_ROOTS", dir+", /definitely/not/here")
	var out bytes.Buffer
	roots := chooseRoots(nil, &out, false)
	if len(roots) != 1 || roots[0] != dir {
		t.Fatalf("roots = %v, want [%s]", roots, dir)
	}
}

func TestProgressRendererNonTTY(t *testing.T) {
	var out bytes.Buffer
	render := progressRenderer(&out)
	render(index.ProgressInfo{Done: 1, Total: 2, Rate: 4, Path: "a.md"})
	render(index.ProgressInfo{Done: 2, Total: 2, Rate: 5, Path: "b.md"})
	got := out.String()
	if !strings.Contains(got, "100%") || !strings.Contains(got, "2/2") {
		t.Fatalf("unexpected progress output:\n%s", got)
	}
}
