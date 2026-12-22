package mcp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func preset(name string) *Preset {
	for i := range Presets {
		if Presets[i].Name == name {
			return &Presets[i]
		}
	}
	return nil
}

// Meta returns what the model is told about a server and the words that make Ollacode
// connect it ahead of time: its own settings first, then the preset of the same name.
func Meta(name string, cfg *jscompat.Value) (about string, triggers []string) {
	p := preset(name)
	if v := cfg.Get("about"); v.Kind() != jscompat.Null {
		about = v.Text()
	} else if v := cfg.Get("description"); v.Kind() != jscompat.Null {
		about = v.Text()
	} else if p != nil {
		about = p.About
	}
	if v := cfg.Get("triggers"); v.Kind() != jscompat.Null {
		for _, w := range v.Items() {
			triggers = append(triggers, w.Text())
		}
	} else if p != nil {
		triggers = slices.Clone(p.Triggers)
	} else {
		triggers = []string{name}
	}
	for i, w := range triggers {
		triggers[i] = jscompat.Lower(w)
	}
	return
}

func wordByte(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// MatchesTriggers reports whether the text contains one of the words. Words that start
// with an ASCII letter or digit must start at a word boundary where they first appear.
func MatchesTriggers(text string, triggers []string) bool {
	s := jscompat.Lower(text)
	return slices.ContainsFunc(triggers, func(w string) bool {
		i := strings.Index(s, w)
		return i >= 0 && (w == "" || !wordByte(w[0]) || i == 0 || !wordByte(s[i-1]))
	})
}

// PresetDefinition returns nil for an unknown name.
func PresetDefinition(name, cwd string) *jscompat.Value {
	p := preset(name)
	if p == nil {
		return nil
	}
	v, _ := jscompat.Parse([]byte(p.Definition))
	return v.MapStrings(func(s string) string {
		if s == "$CWD" {
			return cwd
		}
		return s
	})
}

// Scope is user or project.
func settingsFile(home config.Home, scope, cwd string) string {
	if scope == "project" {
		return config.ProjectConfig(cwd)
	}
	return home.UserConfig()
}

func edit(home config.Home, scope, cwd string, f func(servers *jscompat.Value) error) (string, error) {
	file := settingsFile(home, scope, cwd)
	return file, config.Update(file, func(c *jscompat.Value) error {
		if c.Get("mcpServers").Kind() == jscompat.Null {
			if err := c.Set("mcpServers", jscompat.NewObject()); err != nil {
				return err
			}
		}
		if c.Get("mcpServers").Kind() != jscompat.Object {
			return errors.New("mcpServers는 객체여야 합니다")
		}
		return f(c.Get("mcpServers"))
	})
}

func Add(home config.Home, name string, def *jscompat.Value, scope, cwd string) (file string, err error) {
	return edit(home, scope, cwd, func(s *jscompat.Value) error { return s.Set(name, def) })
}

// Remove writes null, which also hides a server of the defaults or of another file.
func Remove(home config.Home, name, scope, cwd string) error {
	null, _ := jscompat.Parse([]byte("null"))
	_, err := edit(home, scope, cwd, func(s *jscompat.Value) error { return s.Set(name, null) })
	return err
}

// SetFlag changes disabled or essential. def is used when the file does not have the server yet.
func SetFlag(home config.Home, name, flag string, on bool, def *jscompat.Value, scope, cwd string) error {
	_, err := edit(home, scope, cwd, func(s *jscompat.Value) error {
		v := s.Get(name)
		if v.Kind() == jscompat.Null {
			v = def
		}
		if v.Kind() != jscompat.Object {
			return errors.New("서버 설정은 객체여야 합니다")
		}
		v = v.Clone()
		if err := v.Set(flag, on); err != nil {
			return err
		}
		return s.Set(name, v)
	})
	return err
}

type Addition struct {
	Name, Scope string
	Definition  *jscompat.Value
}

// ParseAdd reads the arguments of "mcp add":
//
//	<name> [-s user|project] [-e KEY=VAL]... [-H "Key: Val"]... [-t http|sse] [--url URL | -- <command> [args...]]
//	<name> <command> [args...]
//	<preset>
func ParseAdd(argv []string, cwd string) (Addition, error) {
	if len(argv) == 0 || argv[0] == "" {
		return Addition{}, errors.New("사용법: mcp add <이름> [-s user|project] [-e KEY=VAL] [--url URL | -- <명령> [인자...]]")
	}
	a := Addition{Name: argv[0], Scope: "user"}
	args, rest := argv[1:], []string(nil)
	env, header := jscompat.NewObject(), jscompat.NewObject()
	address, transport := "", ""
loop:
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		var to *string
		switch flag {
		case "--":
			rest = args
			break loop
		case "-s", "--scope":
			to = &a.Scope
		case "--url":
			to = &address
		case "-t", "--transport":
			to = &transport
		case "-e", "--env", "-H", "--header":
			to = new(string)
		default:
			rest = append([]string{flag}, args...)
			break loop
		}
		if len(args) == 0 {
			return Addition{}, fmt.Errorf("%s 뒤에 값이 필요합니다", flag)
		}
		*to = args[0]
		args = args[1:]
		var err error
		switch flag {
		case "-e", "--env":
			k, v, _ := strings.Cut(*to, "=")
			err = env.Set(k, v)
		case "-H", "--header":
			k, v, _ := strings.Cut(*to, ":")
			err = header.Set(jscompat.Trim(k), jscompat.Trim(v))
		}
		if err != nil {
			return Addition{}, err
		}
	}
	if a.Scope != "user" && a.Scope != "project" {
		return Addition{}, fmt.Errorf("scope는 user 또는 project 여야 합니다: %s", a.Scope)
	}
	if address == "" && len(rest) > 0 && (strings.HasPrefix(rest[0], "http://") || strings.HasPrefix(rest[0], "https://")) {
		address, rest = rest[0], rest[1:]
	}
	def := jscompat.NewObject()
	switch {
	case address != "":
		_ = def.Set("url", address)
		if transport == "sse" {
			_ = def.Set("type", "sse")
		}
		if len(header.Keys()) > 0 {
			_ = def.Set("headers", header)
		}
	case len(rest) > 0:
		_ = def.Set("command", rest[0])
		_ = def.Set("args", strs(rest[1:]))
	default:
		if def = PresetDefinition(a.Name, cwd); def == nil {
			var all []string
			for _, p := range Presets {
				all = append(all, p.Name)
			}
			return Addition{}, fmt.Errorf("'%s'은(는) 프리셋이 아닙니다. 명령이나 --url 을 지정하세요. 프리셋: %s", a.Name, strings.Join(all, ", "))
		}
	}
	if len(env.Keys()) > 0 {
		all := def.Get("env").Clone()
		if all.Kind() != jscompat.Object {
			all = jscompat.NewObject()
		}
		for _, k := range env.Keys() {
			_ = all.Set(k, env.Get(k))
		}
		_ = def.Set("env", all)
	}
	a.Definition = def
	return a, nil
}

func strs(list []string) *jscompat.Value {
	out := make([]*jscompat.Value, len(list))
	for i, s := range list {
		out[i] = jscompat.NewString(s)
	}
	return jscompat.NewArray(out...)
}

// Import is the servers another agent has, by name.
type Import struct {
	Source  string
	Servers *jscompat.Value
}

// Discover reads the MCP settings of claude, codex, agy or all of them.
func Discover(home config.Home, which, cwd string) ([]Import, error) {
	sources := []string{"claude", "codex", "agy"}
	if which != "" && which != "all" {
		if !slices.Contains(sources, which) {
			return nil, fmt.Errorf("알 수 없는 소스: %s (claude, codex, agy, all)", which)
		}
		sources = []string{which}
	}
	var out []Import
	for _, source := range sources {
		servers := jscompat.NewObject()
		add := func(from *jscompat.Value) {
			from = normalize(from)
			for _, name := range from.Keys() {
				_ = servers.Set(name, from.Get(name))
			}
		}
		h := string(home)
		switch source {
		case "claude":
			j := readJSON(filepath.Join(h, ".claude.json"))
			add(j.Get("mcpServers"))
			projects := j.Get("projects")
			for _, p := range projects.Keys() {
				if folder(p) == folder(cwd) {
					add(projects.Get(p).Get("mcpServers"))
					break
				}
			}
			add(readJSON(filepath.Join(cwd, ".mcp.json")).Get("mcpServers"))
		case "codex":
			add(readCodex(filepath.Join(h, ".codex", "config.toml")))
		case "agy":
			for _, f := range []string{
				filepath.Join(h, ".gemini", "settings.json"),
				filepath.Join(h, ".gemini", "config", "mcp_config.json"),
				filepath.Join(h, ".gemini", "antigravity", "mcp_config.json"),
				filepath.Join(h, ".gemini", "antigravity-cli", "mcp_config.json"),
				filepath.Join(cwd, ".gemini", "settings.json"),
			} {
				add(readJSON(f).Get("mcpServers"))
			}
		}
		out = append(out, Import{source, servers})
	}
	return out, nil
}

func folder(p string) string {
	return jscompat.Lower(strings.TrimRight(strings.ReplaceAll(p, `\`, "/"), "/"))
}

// readJSON returns nil for a missing or broken file: it belongs to another program.
func readJSON(file string) *jscompat.Value {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	v, err := jscompat.Parse(bytes.TrimPrefix(b, []byte("\ufeff")))
	if err != nil {
		return nil
	}
	return v
}

// normalize keeps the settings Ollacode understands.
func normalize(servers *jscompat.Value) *jscompat.Value {
	out := jscompat.NewObject()
	for _, name := range servers.Keys() {
		s, def := servers.Get(name), jscompat.NewObject()
		copyTo := func(key, from string) {
			if v := s.Get(from); v.Truthy() {
				_ = def.Set(key, v)
			}
		}
		var address *jscompat.Value
		for _, key := range []string{"url", "serverUrl", "httpUrl"} {
			if v := s.Get(key); v.Kind() != jscompat.Null {
				address = v
				break
			}
		}
		if address.Truthy() {
			_ = def.Set("url", address)
			if s.Get("type").Text() == "sse" {
				_ = def.Set("type", "sse")
			}
			copyTo("headers", "headers")
			copyTo("headers", "http_headers") // Codex
		} else if s.Get("command").Truthy() {
			_ = def.Set("command", s.Get("command"))
			if v := s.Get("args"); v.Kind() != jscompat.Null {
				_ = def.Set("args", v)
			} else {
				_ = def.Set("args", jscompat.NewArray())
			}
			copyTo("env", "env")
			copyTo("cwd", "cwd")
		} else {
			continue
		}
		if s.Get("disabled").Truthy() || s.Get("enabled").Kind() == jscompat.Bool && !s.Get("enabled").Truthy() {
			_ = def.Set("disabled", true)
		}
		_ = out.Set(name, def)
	}
	return out
}

// readCodex keeps the order of the file, which a Go map would lose.
func readCodex(file string) *jscompat.Value {
	var data map[string]any
	meta, err := toml.DecodeFile(file, &data)
	if err != nil {
		return nil
	}
	root := jscompat.NewObject()
	for _, key := range meta.Keys() {
		if len(key) < 2 || key[0] != "mcp_servers" {
			continue
		}
		var value any = data
		for _, part := range key {
			table, _ := value.(map[string]any)
			value = table[part]
		}
		at, last := root, len(key)-1
		for _, part := range key[1:last] {
			if at.Get(part) == nil {
				_ = at.Set(part, jscompat.NewObject())
			}
			at = at.Get(part)
		}
		if _, table := value.(map[string]any); !table {
			_ = at.Set(key[last], value)
		} else if at.Get(key[last]) == nil {
			_ = at.Set(key[last], jscompat.NewObject())
		}
	}
	return root
}
