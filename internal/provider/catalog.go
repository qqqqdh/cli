package provider

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// ModelInfo is one row of the model list. Variants maps an effort to a full model name
// for Antigravity, which has a model for every effort.
type ModelInfo struct {
	Model       string            `json:"model"`
	Description string            `json:"description,omitempty"`
	Label       string            `json:"label"`
	Efforts     []string          `json:"efforts"`
	Variants    map[string]string `json:"variants,omitempty"`
}

var (
	labels  = []string{"없음", "최소", "낮음", "보통", "높음", "매우 높음", "최대", "울트라", "지속"}
	modelID = regexp.MustCompile(`^[a-zA-Z0-9][\w./:[\]-]*$`)
	newline = regexp.MustCompile(`\r?\n`)
	tabs    = regexp.MustCompile(`\t+`)
)

// ParseCatalog reads models_cache.json of Codex, the initialize reply of Claude or the
// table of "agy models".
func ParseCatalog(provider, data string) ([]ModelInfo, error) {
	models := []ModelInfo{}
	add := func(m *jscompat.Value, id, label string, efforts []string) {
		name := m.Get(id)
		if name.Kind() != jscompat.String || !modelID.MatchString(name.Text()) {
			return
		}
		info := ModelInfo{Model: name.Text(), Label: name.Text(), Efforts: efforts}
		if d := m.Get("description"); d.Kind() == jscompat.String {
			info.Description = jscompat.StripVT(d.Text())
		}
		if m.Get(label).Truthy() {
			info.Label = m.Get(label).Text()
		}
		models = append(models, info)
	}
	switch provider {
	case "codex":
		cache, err := jscompat.Parse([]byte(data))
		if err != nil {
			return nil, err
		}
		for _, m := range cache.Get("models").Items() {
			efforts := []string{}
			for _, e := range m.Get("supported_reasoning_levels").Items() {
				if e.Get("effort").Kind() == jscompat.String {
					efforts = append(efforts, e.Get("effort").Text())
				}
			}
			if m.Get("visibility").Text() != "hide" {
				add(m, "slug", "display_name", efforts)
			}
		}
	case "claude":
		for _, line := range newline.Split(data, -1) {
			reply, err := jscompat.Parse([]byte(line))
			if err != nil {
				continue
			}
			for _, m := range reply.Get("response").Get("response").Get("models").Items() {
				efforts := []string{}
				for _, e := range m.Get("supportedEffortLevels").Items() {
					if e.Kind() == jscompat.String {
						efforts = append(efforts, e.Text())
					}
				}
				if m.Get("value").Text() != "default" {
					add(m, "value", "displayName", efforts)
				}
			}
		}
	default:
		rows := map[string]int{}
		for _, line := range newline.Split(data, -1) {
			cells := tabs.Split(jscompat.Trim(line), -1)
			if len(cells) < 2 || cells[1] == "" || !modelID.MatchString(cells[0]) {
				continue
			}
			id, title := cells[0], cells[1]
			key, label, effort := id, title, id[strings.LastIndex(id, "-")+1:]
			if slices.Contains(levels, effort) && strings.HasSuffix(jscompat.Lower(title), "("+effort+")") {
				key = id[:max(0, len(id)-len(effort)-1)]
				label = jscompat.Trim(title[:len(title)-len(effort)-2])
			} else {
				effort = ""
			}
			at, ok := rows[key]
			if !ok {
				description := "Antigravity · " + key
				if strings.HasPrefix(title, "Orchestrator") {
					description = "작업 분담"
				}
				at = len(models)
				rows[key] = at
				models = append(models, ModelInfo{Model: id, Label: label, Description: description, Efforts: []string{}, Variants: map[string]string{}})
			}
			if effort != "" {
				models[at].Variants[effort] = id
				models[at].Efforts = append(models[at].Efforts, effort)
			}
		}
	}
	return models, nil
}

type cached struct {
	models []ModelInfo
	time   time.Time
}

// Catalog lists the models of a provider and remembers them for five minutes.
func (c *Client) Catalog(ctx context.Context, provider string) ([]ModelInfo, error) {
	c.mu.Lock()
	hit, ok := c.catalogs[provider]
	c.mu.Unlock()
	if ok && time.Since(hit.time) < 5*time.Minute {
		return hit.models, nil
	}
	data, err := c.models(ctx, provider)
	if err != nil {
		return nil, err
	}
	models, err := ParseCatalog(provider, data)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("모델 목록 없음")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.catalogs == nil {
		c.catalogs = map[string]cached{}
	}
	c.catalogs[provider] = cached{models, time.Now()}
	return models, nil
}

func (c *Client) models(ctx context.Context, provider string) (string, error) {
	if provider == "codex" {
		root := os.Getenv("CODEX_HOME")
		if root == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			root = filepath.Join(home, ".codex")
		}
		data, err := os.ReadFile(filepath.Join(root, "models_cache.json"))
		return string(data), err
	}
	args, input := []string{"models"}, ""
	if provider == "claude" {
		args = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--tools", "", "--strict-mcp-config", "--no-session-persistence"}
		input = `{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}` + "\n"
	}
	command, err := Executable(provider, Model, "")
	if err != nil {
		return "", err
	}
	dir, err := c.workspace(provider)
	if err != nil {
		return "", err
	}
	out, _, err := c.output(ctx, Command{Path: command[0], Args: append(command[1:len(command):len(command)], args...), Dir: dir}, input, 15*time.Second, 4<<20)
	return jscompat.StripVT(out), err
}

// Row is a line of a selection list.
type Row struct {
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

// Choice is a model with its effort. Empty fields mean the default of the program.
type Choice struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// Choose lets the user pick a model and an effort. pick returns a negative number when
// the user cancels, and then ok is false. failed says that the list could not be read.
// quick skips the model list: "pick" asks for the effort, any other value sets it.
func Choose(pick func(title string, rows []Row, initial int) int, provider string, current Choice, models []ModelInfo, failed bool, quick string) (choice Choice, ok bool, err error) {
	matches := func(m ModelInfo) bool {
		if m.Model == current.Model {
			return true
		}
		for _, id := range m.Variants {
			if id == current.Model {
				return true
			}
		}
		return false
	}
	all := append([]ModelInfo{{Label: "CLI 기본 모델"}}, models...)
	if current.Model != "" && !slices.ContainsFunc(all, matches) {
		all = append(all, ModelInfo{Label: current.Model, Model: current.Model, Efforts: []string{current.Effort}})
	}
	at := max(0, slices.IndexFunc(all, matches))
	if quick != "" && (current.Model == "" || at == 0 || !slices.ContainsFunc(all[at].Efforts, func(e string) bool { return e != "" }) || failed) {
		return choice, false, errors.New("지원하는 세부 모델을 /model 에서 먼저 선택하세요.")
	}
	if quick == "" {
		title := provider + " · 세부 모델"
		if failed {
			title += " · 목록 조회 실패, CLI 로그인 확인"
		}
		rows := make([]Row, len(all))
		for i, m := range all {
			hint := m.Description
			if hint == "" && slices.ContainsFunc(m.Efforts, func(e string) bool { return e != "" }) {
				hint = "추론 설정 가능"
			} else if hint == "" && m.Model != "" {
				hint = "추론 기본값"
			}
			if i == at {
				hint = strings.TrimSuffix("(현재) · "+hint, " · ")
			}
			rows[i] = Row{m.Label, hint}
		}
		if at = pick(title, rows, at); at < 0 {
			return choice, false, nil
		}
	}
	row := all[at]
	var options []string
	if row.Variants == nil {
		options = []string{""}
	}
	for _, level := range levels {
		if slices.Contains(row.Efforts, level) {
			options = append(options, level)
		}
	}
	if len(options) == 0 || len(options) == 1 && options[0] == "" {
		return Choice{Model: row.Model}, true, nil
	}
	result := func(effort string) Choice {
		if row.Variants != nil {
			return Choice{row.Variants[effort], effort}
		}
		return Choice{row.Model, effort}
	}
	if quick != "" && quick != "pick" {
		level := quick
		if quick == "default" {
			level = ""
		}
		if !slices.Contains(options, level) {
			names := make([]string, len(options))
			for i, o := range options {
				names[i] = cmp.Or(o, "default")
			}
			return choice, false, errors.New("지원 단계 · " + strings.Join(names, " / "))
		}
		return result(level), true, nil
	}
	selected := ""
	if row.Variants != nil {
		id := row.Model
		if matches(row) {
			id = current.Model
		}
		for _, e := range options {
			if row.Variants[e] == id {
				selected = e
			}
		}
	} else if matches(row) {
		selected = current.Effort
	}
	rows := make([]Row, len(options))
	for i, e := range options {
		rows[i] = Row{Label: "CLI 기본값"}
		if e != "" {
			rows[i] = Row{labels[slices.Index(levels, e)] + " (" + e + ")", row.Variants[e]}
		}
	}
	at = pick(row.Label+" · 추론 수준", rows, max(0, slices.Index(options, selected)))
	if at < 0 {
		return choice, false, nil
	}
	return result(options[at]), true, nil
}
