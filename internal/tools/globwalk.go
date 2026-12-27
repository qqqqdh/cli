package tools

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// globWalk visits a tree in the order of Node's fs.glob, because the glob tool stops
// after 300 files and the order decides which ones the model sees. Links are not
// followed: the tool refuses every path that goes through one.
type globWalk struct {
	root    string
	exclude func(path string) bool
	yield   func(path string) bool
	seen    map[string]map[string]bool
	results map[string]bool
	queue   []globStep
	next    []globStep
	stopped bool
}

type globPattern struct {
	parts   []*globPart
	indexes []int
}

type globStep struct {
	path     string
	patterns []globPattern
}

type globEntry struct {
	name string
	dir  bool
}

func (p globPattern) at(i int) *globPart {
	if i < 0 || i >= len(p.parts) {
		return nil
	}
	return p.parts[i]
}

func (p globPattern) key(i int) string {
	var b strings.Builder
	for ; i < len(p.parts); i++ {
		b.WriteString(p.parts[i].raw)
		if i < len(p.parts)-1 {
			b.WriteByte('/')
		}
	}
	return b.String()
}

func walkGlob(ctx context.Context, root, pattern string, exclude func(string) bool, yield func(string) bool) error {
	sets, err := parseGlobs(pattern)
	if err != nil {
		return err
	}
	w := &globWalk{root: root, exclude: exclude, yield: yield, seen: map[string]map[string]bool{}, results: map[string]bool{}}
	first := globStep{path: "."}
	for _, parts := range sets {
		first.patterns = append(first.patterns, globPattern{parts, []int{0}})
	}
	w.queue = []globStep{first}
	for len(w.queue) > 0 && !w.stopped {
		if err := ctx.Err(); err != nil {
			return err
		}
		step := w.queue[len(w.queue)-1]
		w.queue = w.queue[:len(w.queue)-1]
		for _, p := range step.patterns {
			w.visit(step.path, p)
		}
		w.queue = append(w.queue, w.next...)
		w.next = nil
	}
	return nil
}

func (w *globWalk) add(p string) {
	if !w.results[p] && !w.stopped {
		w.results[p] = true
		w.stopped = !w.yield(p)
	}
}

func (w *globWalk) push(p string, g globPattern) {
	if w.exclude(p) {
		return
	}
	for i := range w.next {
		if w.next[i].path == p {
			w.next[i].patterns = append(w.next[i].patterns, g)
			return
		}
	}
	w.next = append(w.next, globStep{p, []globPattern{g}})
}

func (w *globWalk) stat(p string) *globEntry {
	info, err := os.Lstat(filepath.Join(w.root, filepath.FromSlash(p)))
	if err != nil || info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return nil
	}
	return &globEntry{path.Base(p), info.IsDir()}
}

// libuv sorts Unix directory entries by name and uses native order on Windows.
func readNames(dir string) ([]fs.DirEntry, error) {
	if runtime.GOOS != "windows" {
		return os.ReadDir(dir)
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func (w *globWalk) children(p string) (out []globEntry) {
	list, _ := readNames(filepath.Join(w.root, filepath.FromSlash(p)))
	for _, e := range list {
		if e.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			out = append(out, globEntry{e.Name(), e.IsDir()})
		}
	}
	return
}

func (w *globWalk) visit(at string, g globPattern) {
	cache := w.seen[at]
	if cache == nil {
		cache = map[string]bool{}
		w.seen[at] = cache
	}
	before := len(cache)
	for _, i := range g.indexes {
		cache[g.key(i)] = true
	}
	if len(cache) != before+len(g.indexes) {
		return
	}
	has := func(i int) bool { return slices.Contains(g.indexes, i) }
	self := w.stat(at)
	isDir := self != nil && self.dir
	last := len(g.parts) - 1
	end := g.at(last)
	endName := end.name != nil
	isLast := has(last) || endName && *end.name == "" && isDir && has(last-1) && g.at(last-1) != nil && g.at(last-1).globstar
	if start := g.at(0); has(0) && start.name != nil && *start.name == "." {
		w.push(".", globPattern{g.parts, []int{1}})
		return
	}
	if isLast && endName {
		p := path.Join(at, *end.name)
		if w.stat(p) != nil && (*end.name != "" || isDir) {
			w.add(p)
		}
		if len(g.indexes) == 1 && has(last) {
			return
		}
	} else if dotStart := g.at(0).name != nil && *g.at(0).name == "."; isLast && end.globstar && (at != "." || dotStart || last == 0 && self != nil) {
		w.add(at)
	}
	if !isDir {
		return
	}
	var children []globEntry
	if only := g.at(g.indexes[0]); len(g.indexes) == 1 && only != nil && only.name != nil {
		e := w.stat(path.Join(at, *only.name))
		if e == nil {
			return
		}
		e.name = *only.name
		children = []globEntry{*e}
	} else {
		children = w.children(at)
	}
	for _, e := range children {
		if w.stopped {
			return
		}
		p := path.Join(at, e.name)
		var sub []int
		more := func(i int) {
			if !slices.Contains(sub, i) {
				sub = append(sub, i)
			}
		}
		for _, i := range g.indexes {
			if c := w.seen[p]; c[g.key(i)] || c[g.key(i+1)] {
				return // Node stops the whole folder here too
			}
			cur, next := g.at(i), g.at(i+1)
			switch {
			case cur == nil:
			case cur.globstar:
				dot := strings.HasPrefix(e.name, ".")
				hit := next.test(e.name)
				if dot && !hit || w.exclude(e.name) {
					continue
				}
				if e.dir {
					more(i)
				} else if i == last {
					w.add(p)
				}
				if hit && i+1 == last && !isLast {
					w.add(p)
				} else if hit && e.dir {
					more(i + 2)
				}
				if first := g.at(0).name; e.dir && (hit || first != nil && *first == ".") {
					more(i + 1)
				}
			case cur.name != nil:
				if cur.test(e.name) && i != last {
					more(i + 1)
				} else if *cur.name == "." && next.test(e.name) {
					if i+1 == last {
						w.add(p)
					} else {
						more(i + 2)
					}
				}
			case cur.test(e.name):
				if i == last {
					w.add(p)
				} else if e.dir {
					more(i + 1)
				}
			}
		}
		if len(sub) > 0 {
			w.push(p, globPattern{g.parts, sub})
		}
	}
}
