package mcp

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// identity changes with the definition of a server, which makes a cached list stale.
func (m *Manager) identity(cfg *jscompat.Value) string {
	null, _ := jscompat.Parse([]byte("null"))
	var parts []*jscompat.Value
	for _, key := range []string{"command", "args", "url", "env", "cwd"} {
		v := cfg.Get(key)
		if v == nil {
			v = null
		}
		parts = append(parts, v)
	}
	h := sha1.New()
	h.Write(jscompat.NewArray(parts...).Normalize().Bytes()) // numbers as JavaScript writes them
	if cfg.Get("builtin").Text() == "duo" {
		h.Write([]byte(m.opt.CatalogVersion))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (m *Manager) catalogFile(name string) string {
	if m.opt.CacheDir == "" || name == "" || strings.ContainsAny(name, `/\:`) || strings.HasPrefix(name, "..") {
		return ""
	}
	return filepath.Join(m.opt.CacheDir, name+".json")
}

func (m *Manager) readCatalog(name string, cfg *jscompat.Value) ([]Tool, bool) {
	file := m.catalogFile(name)
	if file == "" {
		return nil, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	v, err := jscompat.Parse(b)
	if err != nil || v.Get("hash").Text() != m.identity(cfg) || v.Get("tools").Kind() != jscompat.Array {
		return nil, false
	}
	tools := []Tool{}
	for _, t := range v.Get("tools").Items() {
		tools = append(tools, newTool(t))
	}
	return tools, true
}

// writeCatalog may fail: the list is only a shortcut.
func (m *Manager) writeCatalog(name string, cfg *jscompat.Value, tools []Tool) {
	file := m.catalogFile(name)
	if file == "" || os.MkdirAll(m.opt.CacheDir, 0o700) != nil {
		return
	}
	list := make([]*jscompat.Value, len(tools))
	for i, t := range tools {
		list[i] = t.Definition
	}
	v := jscompat.NewObject()
	_ = v.Set("hash", m.identity(cfg))
	_ = v.Set("updated", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	_ = v.Set("tools", jscompat.NewArray(list...))
	_ = atomicfile.Write(file, v.Bytes(), 0o600)
}
