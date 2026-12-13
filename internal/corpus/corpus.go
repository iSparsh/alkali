// Package corpus finds the files Alkali should index. It owns the filesystem
// walk and the ingestion policy. An optional PathLister can add external
// candidates, usually dsearch's metastore; the core never imports dsearch.
package corpus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sparsh/alkali/internal/config"
	"github.com/sparsh/alkali/internal/extract"
	"github.com/sparsh/alkali/internal/sensitive"
	"github.com/sparsh/alkali/internal/store"
)

// PathLister is an optional external candidate source, usually dsearch's
// metastore. The core walks the filesystem itself, so a nil PathLister is
// valid and means "walk only".
type PathLister interface {
	Paths(ctx context.Context, keep func(string) bool) ([]string, error)
}

// Discover returns files under the configured roots, filtered and with fresh
// stat information. The returned slice is sorted by path. ds is optional; when
// nil, dsearch is unavailable and only the filesystem walk is used.
func Discover(ctx context.Context, cfg *config.Config, source string, ds PathLister) ([]extract.Source, error) {
	if source == "" {
		source = cfg.Candidate.Source
	}
	switch source {
	case "dsearch":
		paths, err := dsearchPaths(ctx, cfg, ds)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("dsearch metastore %s yielded no files", cfg.Candidate.DsearchMetastore)
		}
		return buildSources(cfg, filterGitIgnored(cfg, paths)), nil
	case "walk":
		paths, err := walkPaths(ctx, cfg)
		if err != nil {
			return nil, err
		}
		return buildSources(cfg, paths), nil
	case "auto", "":
		// Union: dsearch's list (respecting its exclusions) plus a fresh
		// bounded walk, so files added since dsearch last synced still appear.
		seen := map[string]struct{}{}
		if paths, err := dsearchPaths(ctx, cfg, ds); err == nil {
			for p := range filterGitIgnored(cfg, paths) {
				seen[p] = struct{}{}
			}
		}
		if paths, err := walkPaths(ctx, cfg); err == nil {
			for p := range paths {
				seen[p] = struct{}{}
			}
		}
		if len(seen) == 0 {
			return nil, fmt.Errorf("no files found under %v", cfg.Index.Roots)
		}
		return buildSources(cfg, seen), nil
	default:
		return nil, fmt.Errorf("unknown candidate source %q", source)
	}
}

func dsearchPaths(ctx context.Context, cfg *config.Config, ds PathLister) (map[string]struct{}, error) {
	if ds == nil {
		return nil, errors.New("dsearch source is not configured")
	}
	paths, err := ds.Paths(ctx, func(p string) bool {
		return underRoots(p, cfg.Index.Roots) && !excluded(cfg, p)
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		seen[p] = struct{}{}
	}
	return seen, nil
}

func walkPaths(ctx context.Context, cfg *config.Config) (map[string]struct{}, error) {
	seen := map[string]struct{}{}
	for _, root := range cfg.Index.Roots {
		root = filepath.Clean(root)
		st, err := os.Stat(root)
		if err != nil || !st.IsDir() {
			continue
		}
		if cfg.Index.RespectGitignore && addGitRepo(cfg, root, seen) {
			continue
		}
		err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			if err != nil {
				return nil // unreadable subtree: keep going
			}
			if path == root {
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if cfg.Index.RespectGitignore && addGitRepo(cfg, path, seen) {
					return filepath.SkipDir
				}
				if excludedDir(cfg, name) || (cfg.Index.SkipHidden && strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				if cfg.Index.MaxDepth > 0 {
					if rel, err := filepath.Rel(root, path); err == nil {
						if depth(rel) >= cfg.Index.MaxDepth {
							return filepath.SkipDir
						}
					}
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 && !cfg.Index.FollowSymlinks {
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			if excluded(cfg, path) {
				return nil
			}
			seen[path] = struct{}{}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return seen, nil
}

// addGitRepo adds the tracked and non-ignored untracked files of a git repo,
// respecting .gitignore. It returns false when repo is not a git worktree or
// git is unavailable, so callers fall back to the normal walk.
func addGitRepo(cfg *config.Config, repo string, seen map[string]struct{}) bool {
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return false
	}
	out, err := exec.Command("git", "-C", repo, "ls-files", "--cached", "--others", "--exclude-standard", "-z").Output()
	if err != nil {
		return false
	}
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" {
			continue
		}
		p := filepath.Join(repo, filepath.FromSlash(rel))
		if excluded(cfg, p) {
			continue
		}
		seen[p] = struct{}{}
	}
	return true
}

// filterGitIgnored removes dsearch paths that live in a git repository and
// match its ignore rules. dsearch does not expose ignore rules itself, so git
// is the authority. One `git check-ignore` process is used per repository.
func filterGitIgnored(cfg *config.Config, paths map[string]struct{}) map[string]struct{} {
	if !cfg.Index.RespectGitignore {
		return paths
	}
	rootCache := map[string]string{}
	type group struct {
		root string
		rel  map[string]string
	}
	groups := map[string]*group{}
	for p := range paths {
		dir := filepath.Dir(p)
		root, ok := rootCache[dir]
		if !ok {
			root = findGitRoot(dir)
			rootCache[dir] = root
		}
		if root == "" {
			continue
		}
		g := groups[root]
		if g == nil {
			g = &group{root: root, rel: map[string]string{}}
			groups[root] = g
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			g.rel[filepath.ToSlash(rel)] = p
		}
	}
	for _, g := range groups {
		var stdin strings.Builder
		for rel := range g.rel {
			stdin.WriteString(rel)
			stdin.WriteByte(0)
		}
		cmd := exec.Command("git", "-C", g.root, "check-ignore", "--stdin", "-z")
		cmd.Stdin = strings.NewReader(stdin.String())
		out, _ := cmd.Output()
		for _, rel := range strings.Split(string(out), "\x00") {
			if rel == "" {
				continue
			}
			if p, ok := g.rel[filepath.ToSlash(rel)]; ok {
				delete(paths, p)
			}
		}
	}
	return paths
}

func findGitRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func buildSources(cfg *config.Config, paths map[string]struct{}) []extract.Source {
	out := make([]extract.Source, 0, len(paths))
	dataDir := filepath.Clean(cfg.Index.DataDir)
	for p := range paths {
		p = filepath.Clean(p)
		if pathWithin(p, dataDir) {
			continue
		}
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		kind, ext := extract.Detect(p)
		if cfg.Index.SkipLocked && sensitive.IsLocked(p) {
			continue
		}
		if cfg.Index.SkipSensitive && sensitive.IsPath(p) {
			continue
		}
		if kind == store.KindCode {
			if !cfg.Index.IndexCode {
				continue
			}
			if cfg.Index.MaxCodeBytes > 0 && st.Size() > cfg.Index.MaxCodeBytes {
				continue
			}
			if looksGenerated(p) {
				continue
			}
		}
		if kind == store.KindImage && cfg.Index.MinImageBytes > 0 && st.Size() < cfg.Index.MinImageBytes {
			continue
		}
		if kind == store.KindOther && cfg.Index.SkipOther {
			continue
		}
		if cfg.Index.SkipSensitive && (kind == store.KindText || kind == store.KindCode || kind == store.KindOther) {
			if sensitive.FileContentSensitive(p) {
				continue
			}
		}
		rel := p
		for _, root := range cfg.Index.Roots {
			if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
				rel = r
				break
			}
		}
		title := Title(p)
		if kind == store.KindCode {
			// Keep the directory/package context for code retrieval.
			title = strings.TrimSuffix(strings.ReplaceAll(rel, string(filepath.Separator), " "), ext)
		}
		out = append(out, extract.Source{
			Path:    p,
			Rel:     rel,
			Title:   title,
			Kind:    kind,
			Ext:     ext,
			Size:    st.Size(),
			MtimeNS: st.ModTime().UnixNano(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// looksGenerated filters minified assets, lockfiles and files with a
// generated-code banner. These are high-volume, low-semantic-value chunks.
func looksGenerated(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "cargo.lock",
		"go.sum", "poetry.lock", "composer.lock", "gemfile.lock", "flake.lock":
		return true
	}
	for _, suffix := range []string{".min.js", ".min.css", ".map", ".lock"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	head := strings.ToLower(string(buf[:n]))
	for _, marker := range []string{
		"code generated", "do not edit", "@generated", "automatically generated",
		"autogenerated", "this file was generated",
	} {
		if strings.Contains(head, marker) {
			return true
		}
	}
	// A single very long line in a large file is usually minified/generated.
	if len(head) >= 4096 {
		for _, line := range strings.Split(head, "\n") {
			if len(line) > 2000 {
				return true
			}
		}
	}
	return false
}

// Title normalizes a filename into the "title" field the model expects.
func Title(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	base = strings.TrimSuffix(base, ext)
	repl := strings.NewReplacer("_", " ", "-", " ", ".", " ")
	base = repl.Replace(base)
	base = strings.Join(strings.Fields(base), " ")
	if base == "" {
		return filepath.Base(path)
	}
	return base
}

func underRoots(p string, roots []string) bool {
	for _, r := range roots {
		if pathWithin(p, r) {
			return true
		}
	}
	return false
}

func pathWithin(p, root string) bool {
	p = filepath.Clean(p)
	root = filepath.Clean(root)
	if p == root {
		return true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func excluded(cfg *config.Config, p string) bool {
	if cfg.Index.SkipHidden {
		rel := p
		for _, r := range cfg.Index.Roots {
			if x, err := filepath.Rel(r, p); err == nil && !strings.HasPrefix(x, "..") {
				rel = x
				break
			}
		}
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if len(part) > 1 && strings.HasPrefix(part, ".") {
				return true
			}
		}
	}
	base := filepath.Base(p)
	if excludedDir(cfg, base) {
		return true
	}
	for _, g := range cfg.Index.ExcludeGlobs {
		if ok, _ := filepath.Match(g, base); ok {
			return true
		}
		if ok, _ := filepath.Match(g, p); ok {
			return true
		}
	}
	return false
}

func excludedDir(cfg *config.Config, name string) bool {
	for _, d := range cfg.Index.ExcludeDirs {
		if name == d {
			return true
		}
	}
	return false
}

func depth(rel string) int {
	if rel == "." || rel == "" {
		return 0
	}
	return len(strings.Split(rel, string(filepath.Separator)))
}

// Summarize counts candidates by kind for progress output.
func Summarize(files []extract.Source) map[store.Kind]int {
	m := map[store.Kind]int{}
	for _, f := range files {
		m[f.Kind]++
	}
	return m
}
