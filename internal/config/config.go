package config

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

//go:embed defaults.json
var defaultsJSON []byte

// Defaults returns a fresh copy of DEFAULT_CONFIG.
func Defaults() *jscompat.Value {
	v, err := jscompat.Parse(defaultsJSON)
	if err != nil {
		panic(err) // embedded at build time
	}
	if host := os.Getenv("OLLAMA_HOST"); host != "" {
		_ = v.Set("ollamaHost", normalizeHost(host))
	}
	return v
}

func normalizeHost(h string) string {
	if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") {
		h = "http://" + h
	}
	return strings.Replace(strings.TrimRight(h, "/"), "0.0.0.0", "127.0.0.1", 1)
}

// readObject returns nil for a missing or blank file.
func readObject(file string) (*jscompat.Value, error) {
	data, err := atomicfile.Read(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		data = bytes.TrimPrefix(data, []byte("\uFEFF"))
		if jscompat.Trim(string(data)) == "" {
			return nil, nil
		}
		var v *jscompat.Value
		if v, err = jscompat.Parse(data); err == nil {
			if v.Kind() == jscompat.Null {
				return nil, nil
			}
			if v.Kind() == jscompat.Object {
				return v, nil
			}
			err = errors.New("JSON 객체가 아닙니다")
		}
	}
	return nil, fmt.Errorf("설정 파일을 읽지 못했습니다: %s: %w", file, err)
}

// Loaded is the merged configuration. Warnings name files that were skipped.
type Loaded struct {
	Config   *jscompat.Value
	Warnings []error
}

// Load merges defaults, ~/.ollacode/config.json and, when trusted, the project's
// settings. Built-in MCP servers keep their "builtin" marker; the MCP package
// decides how to start them.
func (h Home) Load(cwd string, initializeUser bool) (Loaded, error) {
	if initializeUser {
		if _, err := os.Stat(h.UserConfig()); errors.Is(err, fs.ErrNotExist) {
			if err := writeConfig(h.UserConfig(), Defaults()); err != nil {
				return Loaded{}, err
			}
		}
	}
	out := Loaded{Config: Defaults()}
	files := []string{h.UserConfig()}
	if h.Trusted(cwd) {
		files = append(files, ProjectConfig(cwd))
	}
	for i, file := range files {
		layer, err := readObject(file)
		if err != nil {
			out.Warnings = append(out.Warnings, err)
			continue
		}
		if i > 0 { // a project can never raise permissions
			layer.Delete("permissionMode")
			layer.Delete("restricted")
		}
		if err := merge(out.Config, layer); err != nil {
			return Loaded{}, fmt.Errorf("%s: %w", file, err)
		}
	}
	host := out.Config.Get("ollamaHost")
	if host.Kind() != jscompat.String {
		return Loaded{}, errors.New("ollamaHost는 문자열이어야 합니다")
	}
	return out, out.Config.Set("ollamaHost", normalizeHost(host.Text()))
}

func merge(to, layer *jscompat.Value) error {
	for _, key := range layer.Keys() {
		v := layer.Get(key)
		switch key {
		case "mcpServers", "providerModels", "providerEfforts":
			if !v.Truthy() {
				continue
			}
			if v.Kind() != jscompat.Object {
				return fmt.Errorf("%s는 객체여야 합니다", key)
			}
			group := to.Get(key)
			for _, name := range v.Keys() {
				if key == "mcpServers" && v.Get(name).Kind() == jscompat.Null {
					group.Delete(name)
				} else if err := group.Set(name, v.Get(name)); err != nil {
					return err
				}
			}
		default:
			if err := to.Set(key, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeConfig follows a linked settings file and keeps its permissions.
func writeConfig(file string, v *jscompat.Value) error {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	perm := fs.FileMode(0o600)
	if info, err := os.Stat(file); err == nil {
		perm = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(file, v.Indented(), perm)
}

// Update changes one settings file. Unlike 2.0.22 it refuses to replace a file
// it cannot parse, because that would discard everything the user wrote in it.
func Update(file string, mutate func(*jscompat.Value) error) error {
	v, err := readObject(file)
	if err != nil {
		return err
	}
	if v == nil {
		v = jscompat.NewObject()
	}
	if err := mutate(v); err != nil {
		return err
	}
	return writeConfig(file, v)
}

func child(v *jscompat.Value, key string) (*jscompat.Value, error) {
	if c := v.Get(key); c.Kind() == jscompat.Object {
		return c, nil
	} else if c.Kind() != jscompat.Null {
		return nil, fmt.Errorf("%s는 객체여야 합니다", key)
	}
	err := v.Set(key, jscompat.NewObject())
	return v.Get(key), err
}

// put stores s, or removes the key when s is empty (undefined in JavaScript).
func put(v *jscompat.Value, key, s string) error {
	if s == "" {
		v.Delete(key)
		return nil
	}
	return v.Set(key, s)
}

// SaveModelChoice remembers the model and reasoning effort chosen for a provider.
func (h Home) SaveModelChoice(provider, model, effort string) error {
	return Update(h.UserConfig(), func(c *jscompat.Value) error {
		for key, value := range map[string]string{"providerModels": model, "providerEfforts": effort} {
			group, err := child(c, key)
			if err != nil {
				return err
			}
			if err := put(group, provider, value); err != nil {
				return err
			}
		}
		return nil
	})
}

// WorkerModels lists the model of every provider, with its effort when one is set.
func WorkerModels(cfg *jscompat.Value) *jscompat.Value {
	out := jscompat.NewObject()
	models := cfg.Get("providerModels")
	for _, name := range models.Keys() {
		model, effort := models.Get(name), cfg.Get("providerEfforts").Get(name)
		if model.Truthy() && effort.Truthy() {
			pair := jscompat.NewObject()
			_ = pair.Set("model", model)
			_ = pair.Set("effort", effort)
			model = pair
		}
		_ = out.Set(name, model)
	}
	return out
}

// Policy is the user's rule set for one provider.
type Policy struct {
	Rules        map[string]bool
	SandboxFiles []string
	HasSandbox   bool
}

// Denied reports an explicit false. Missing rules allow, as in 2.0.22.
func (p Policy) Denied(key string) bool { v, ok := p.Rules[key]; return ok && !v }

// Policy fails when the settings cannot be read, so a broken file never lifts a rule.
func (h Home) Policy(provider string) (Policy, error) {
	p := Policy{Rules: map[string]bool{}}
	data, err := atomicfile.Read(h.UserConfig())
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	var cfg *jscompat.Value
	if err == nil {
		cfg, err = jscompat.Parse(bytes.TrimPrefix(data, []byte("\uFEFF")))
	}
	if err != nil {
		return p, fmt.Errorf("사용자 권한 설정을 읽을 수 없습니다. %s", h.UserConfig())
	}
	all := cfg.Get("policies")
	rules := all.Get(provider)
	for name, v := range map[string]*jscompat.Value{"policies": all, provider: rules} {
		if v.Kind() != jscompat.Null && v.Kind() != jscompat.Object {
			return p, errors.New("권한 설정 오류 · " + name)
		}
	}
	for _, key := range []string{"model", "read", "edit", "shell", "mcp", "write", "network"} {
		v := rules.Get(key)
		if v == nil {
			continue
		}
		if v.Kind() != jscompat.Bool {
			return p, errors.New("권한 설정 오류 · " + key)
		}
		p.Rules[key] = v.Truthy()
	}
	if files := rules.Get("sandboxFiles"); files != nil {
		p.HasSandbox = true // a malformed list allows nothing
		for _, f := range files.Items() {
			if f.Kind() == jscompat.String {
				p.SandboxFiles = append(p.SandboxFiles, f.Text())
			}
		}
	}
	return p, nil
}
