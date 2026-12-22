package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var workers = []string{"claude", "codex", "antigravity"}

const noProfile = "프로젝트 설정 없음 · /profile save"

func (h Home) profileFile(cwd string) (string, error) {
	file, err := h.Storage(cwd, "profiles")
	return file + ".json", err
}

// SaveProfile stores the project's models, roles, budget and windows.
func (h Home) SaveProfile(cwd string, cfg *jscompat.Value, budget int64) (string, error) {
	file, err := h.profileFile(cwd)
	if err != nil {
		return "", err
	}
	p := jscompat.NewObject()
	_ = p.Set("models", WorkerModels(cfg))
	orEmpty := func(key string) *jscompat.Value {
		if v := cfg.Get(key); v.Truthy() {
			return v
		}
		return jscompat.NewObject()
	}
	_ = p.Set("roles", orEmpty("teamRoles"))
	_ = p.Set("budget", budget)
	_ = p.Set("windows", orEmpty("modelWindows"))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	if err := atomicfile.Write(file, p.Bytes(), 0o600); err != nil {
		return "", err
	}
	return string(p.Indented()), nil
}

func (h Home) readProfile(cwd string) (*jscompat.Value, error) {
	file, err := h.profileFile(cwd)
	if err != nil {
		return nil, err
	}
	data, err := atomicfile.Read(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return jscompat.Parse(data)
}

// ShowProfile returns the stored profile as text.
func (h Home) ShowProfile(cwd string) (string, error) {
	p, err := h.readProfile(cwd)
	if err != nil {
		return "", err
	}
	if p == nil {
		return noProfile, nil
	}
	return string(p.Indented()), nil
}

// LoadProfile applies the stored profile to cfg. Nothing changes when it is invalid.
// The returned budget equals current when the profile has none.
func (h Home) LoadProfile(cwd string, cfg *jscompat.Value, current int64) (text string, budget int64, err error) {
	p, err := h.readProfile(cwd)
	if err != nil {
		return "", current, err
	}
	if p == nil {
		return noProfile, current, nil
	}
	models := p.Get("models")
	if models.Kind() != jscompat.Object {
		return "", current, errors.New("모델 설정 오류")
	}
	for _, name := range workers {
		if m := models.Get(name); m.Truthy() && m.Kind() != jscompat.String && m.Get("model").Kind() != jscompat.String {
			return "", current, errors.New("모델 설정 오류")
		}
	}
	budget = current
	if b := p.Get("budget"); b != nil {
		s := b.Text()
		if b.Kind() != jscompat.String {
			s = string(b.Bytes())
		}
		if budget, err = ParseBudget(s); err != nil {
			return "", current, err
		}
	}
	names, err := child(cfg, "providerModels")
	if err != nil {
		return "", current, err
	}
	efforts, err := child(cfg, "providerEfforts")
	if err != nil {
		return "", current, err
	}
	move := func(to *jscompat.Value, key string, v *jscompat.Value) {
		if v == nil {
			to.Delete(key)
		} else {
			_ = to.Set(key, v.Clone())
		}
	}
	for _, name := range workers {
		m := models.Get(name)
		if m.Kind() == jscompat.String {
			move(names, name, m)
		} else {
			move(names, name, m.Get("model"))
		}
		move(efforts, name, m.Get("effort"))
	}
	move(cfg, "teamRoles", p.Get("roles"))
	move(cfg, "modelWindows", p.Get("windows"))
	return string(p.Indented()), budget, nil
}

var roleArg = regexp.MustCompile(`^(claude|codex|antigravity)[` + jscompat.Space + `]+([^\n\r\x{2028}\x{2029}]+)$`)

// SetRole handles "/role <model> <instruction|off>".
func SetRole(cfg *jscompat.Value, arg string) (string, error) {
	m := roleArg.FindStringSubmatch(arg)
	if m == nil || jscompat.Len(m[2]) > 500 {
		return "", errors.New("/role claude|codex|antigravity 역할 설명")
	}
	roles, err := child(cfg, "teamRoles")
	if err != nil {
		return "", err
	}
	text := m[2]
	if text == "off" {
		text = ""
	}
	if err := roles.Set(m[1], text); err != nil {
		return "", err
	}
	if text == "" {
		text = "기본 역할"
	}
	return m[1] + " · " + text, nil
}

// SetWindow handles "/window <tokens|default>" for one model. An empty value changes nothing.
func SetWindow(cfg *jscompat.Value, model, value string) error {
	if value == "" {
		return nil
	}
	windows, err := child(cfg, "modelWindows")
	if err != nil {
		return err
	}
	if value == "default" {
		windows.Delete(model)
		return nil
	}
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil || n < 2048 || n > 2000000 {
		return errors.New("/window 2048~2000000 | default")
	}
	return windows.Set(model, n)
}
