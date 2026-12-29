// Package skills finds and renders SKILL.md files shared by several agents.
package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/skills/computeruse"
)

type Skill struct {
	Name, Description, ArgumentHint string
	Dir, File                       string
	Source                          string // project, user, builtin, claude, codex, agy, external
	Core                            bool   // listed in the system prompt
}

type Options struct {
	ComputerUse bool // include the native CLI's embedded skill without a skills directory
	Home     config.Home
	CWD      string
	Bundled  string   // folder with the built-in skills
	External []string // folders shared with other agents; ~ is expanded
}

// Registry holds the skills found by the last Reload.
type Registry struct {
	opt    Options
	skills []Skill
}

func New(opt Options) *Registry {
	r := &Registry{opt: opt}
	r.Reload()
	return r
}

var (
	frontmatter = regexp.MustCompile(`(?s)^---\r?\n(.*?)\r?\n---\r?\n?(.*)$`)
	lineBreak   = regexp.MustCompile(`\r?\n`)
	field       = regexp.MustCompile(`^([\w-]+):[` + jscompat.Space + `]*(.*)$`)
	blockMark   = regexp.MustCompile(`^[>|][+-]?$`)
	termBreak   = regexp.MustCompile(`[` + jscompat.Space + `,_\-/]+`)
	phrase      = regexp.MustCompile(`["“]([^"”]{2,40})["”]`)
	validName   = regexp.MustCompile(`^[a-z][a-z0-9-]{1,47}$`)
	deviceName  = regexp.MustCompile(`^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)
)

// Frontmatter parses the YAML subset used by SKILL.md: "key: value" and > or | blocks.
func Frontmatter(text string) (meta map[string]string, body string) {
	meta = map[string]string{}
	m := frontmatter.FindStringSubmatch(strings.TrimPrefix(text, "\uFEFF"))
	if m == nil {
		return meta, text
	}
	lines := lineBreak.Split(m[1], -1)
	for i := 0; i < len(lines); i++ {
		kv := field.FindStringSubmatch(lines[i])
		if kv == nil {
			continue
		}
		value := kv[2]
		if blockMark.MatchString(value) {
			var block []string
			for i+1 < len(lines) && (lines[i+1] == "" || strings.IndexFunc(lines[i+1], jscompat.IsSpace) == 0) {
				i++
				block = append(block, jscompat.Trim(lines[i]))
			}
			if value[0] == '>' {
				value = jscompat.Collapse(strings.Join(block, " "))
			} else {
				value = strings.Join(block, "\n")
			}
			value = jscompat.Trim(value)
		} else {
			value = jscompat.Trim(value)
			if n := len(value); n >= 2 && (value[0] == '\'' || value[0] == '"') && value[n-1] == value[0] {
				value = value[1 : n-1]
			}
		}
		meta[kv[1]] = value
	}
	return meta, m[2]
}

func (r *Registry) userDir() string { return r.opt.Home.Skills() }

// sources lists folders by priority: the first skill with a name wins.
func (r *Registry) sources() []Skill {
	project := func(dir string) Skill {
		return Skill{Dir: filepath.Join(r.opt.CWD, dir, "skills"), Source: "project", Core: true}
	}
	all := []Skill{
		project(".ollacode"),
		{Dir: r.userDir(), Source: "user", Core: true},
		{Dir: r.opt.Bundled, Source: "builtin", Core: true},
		project(".claude"),
		project(".agents"),
	}
	for _, d := range r.opt.External {
		all = append(all, Skill{Dir: r.opt.Home.Expand(d), Source: label(d)})
	}
	if !r.opt.Home.Trusted(r.opt.CWD) {
		all = slices.DeleteFunc(all, func(s Skill) bool { return s.Source == "project" })
	}
	return all
}

func label(dir string) string {
	switch {
	case strings.Contains(dir, ".claude"):
		return "claude"
	case strings.Contains(dir, ".codex"):
		return "codex"
	case strings.Contains(dir, ".gemini"):
		return "agy"
	}
	return "external"
}

// Reload scans every source again.
func (r *Registry) Reload() {
	r.skills = nil
	seen := map[string]bool{}
	for _, src := range r.sources() {
		if src.Source == "builtin" && r.opt.ComputerUse && !seen["computeruse"] {
			meta, _ := Frontmatter(computeruse.Instructions)
			r.skills = append(r.skills, Skill{Name:"computeruse", Description:meta["description"], ArgumentHint:meta["argument-hint"], Source:"builtin", Core:true})
			seen["computeruse"] = true
		}
		if src.Dir == "" {
			continue
		}
		for _, file := range find(src.Dir, 4) {
			text, err := readText(file)
			if err != nil {
				continue
			}
			meta, _ := Frontmatter(text)
			s := Skill{Name: meta["name"], Description: meta["description"], ArgumentHint: meta["argument-hint"],
				Dir: filepath.Dir(file), File: file, Source: src.Source, Core: src.Core}
			if s.Name == "" {
				s.Name = filepath.Base(s.Dir)
			}
			if !seen[s.Name] {
				seen[s.Name] = true
				r.skills = append(r.skills, s)
			}
		}
	}
}

func readText(file string) (string, error) {
	data, err := atomicfile.Read(file)
	return strings.ToValidUTF8(string(data), "\uFFFD"), err
}

// find does not follow links and stops at a folder that is itself a skill.
func find(dir string, depth int) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.Name() == "SKILL.md" && e.Type().IsRegular() {
			return []string{filepath.Join(dir, "SKILL.md")}
		}
	}
	if depth == 0 {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "node_modules" && e.Name() != ".git" {
			out = append(out, find(filepath.Join(dir, e.Name()), depth-1)...)
		}
	}
	return out
}

// List returns every skill in priority order.
func (r *Registry) List() []Skill { return slices.Clone(r.skills) }

// Get finds a skill by name, with or without a leading slash.
func (r *Registry) Get(name string) (Skill, bool) {
	name = jscompat.Trim(strings.TrimPrefix(name, "/"))
	i := slices.IndexFunc(r.skills, func(s Skill) bool { return s.Name == name })
	if i < 0 {
		return Skill{}, false
	}
	return r.skills[i], true
}

// Create adds a user skill from a template and returns its file.
func (r *Registry) Create(name string) (string, error) {
	if _, taken := r.Get(name); taken || !validName.MatchString(name) || deviceName.MatchString(name) {
		return "", errors.New("영문 소문자, 숫자, 하이픈으로 고유 이름 지정 (2~48자)")
	}
	root := r.userDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if jscompat.IsLink(root, info) {
		return "", errors.New("스킬 폴더 링크 거부")
	}
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	file := filepath.Join(dir, "SKILL.md")
	text := "---\nname: " + name + "\ndescription: 변경 사항 검토\n---\n다음 범위의 변경을 검토하고 근거와 테스트 방법을 제시하세요. 파일은 수정하지 마세요.\n\n$ARGUMENTS\n"
	if err := atomicfile.Write(file, []byte(text), 0o600); err != nil {
		return "", err
	}
	r.Reload()
	return file, nil
}

// rank keeps the skills with a positive score, best first and otherwise in order.
func rank(all []Skill, limit int, score func(Skill) int) []Skill {
	type hit struct {
		Skill
		score int
	}
	var hits []hit
	for _, s := range all {
		if n := score(s); n > 0 {
			hits = append(hits, hit{s, n})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	out := make([]Skill, min(limit, len(hits)))
	for i := range out {
		out[i] = hits[i].Skill
	}
	return out
}

// Search ranks skills by keywords in the name and description.
func (r *Registry) Search(query string, limit int) []Skill {
	terms := termBreak.Split(jscompat.Lower(query), -1)
	return rank(r.skills, limit, func(s Skill) (n int) {
		name, desc := jscompat.Lower(s.Name), jscompat.Lower(s.Description)
		for _, t := range terms {
			switch {
			case t == "":
				continue
			case name == t:
				n += 10
			case strings.Contains(name, t):
				n += 4
			}
			if strings.Contains(desc, t) {
				n++
			}
		}
		return n
	})
}

// Suggest returns core skills whose quoted trigger phrases appear in the text.
func (r *Registry) Suggest(text string, limit int) []Skill {
	text = jscompat.Lower(text)
	return rank(r.skills, limit, func(s Skill) (n int) {
		if !s.Core {
			return 0
		}
		for _, m := range phrase.FindAllStringSubmatch(s.Description, -1) {
			p := jscompat.Trim(jscompat.Lower(m[1]))
			if !strings.HasPrefix(p, "/") && jscompat.Len(p) >= 2 && strings.Contains(text, p) {
				n++
			}
		}
		return n
	})
}

// Render returns the instructions for the model with $ARGUMENTS filled in.
func (r *Registry) Render(s Skill, args string) (string, error) {
	if s.Name == "computeruse" && s.Source == "builtin" && s.File == "" && r.opt.ComputerUse {
		_, body := Frontmatter(computeruse.Instructions)
		return strings.ReplaceAll(body, "$ARGUMENTS", args), nil
	}
	text, err := readText(s.File)
	if err != nil {
		return "", err
	}
	_, body := Frontmatter(text)
	body = jscompat.Trim(strings.ReplaceAll(body, "$ARGUMENTS", args))
	return fmt.Sprintf("<skill name=\"%s\" dir=\"%s\">\n(Files referenced by this skill are relative to %s; read them with read_file when needed.)\n\n%s\n</skill>",
		s.Name, s.Dir, s.Dir, body), nil
}

// SearchTool is the result of the search_skills tool.
func (r *Registry) SearchTool(query string) string {
	hits := r.Search(query, 10)
	if len(hits) == 0 {
		return "No skills matched."
	}
	lines := make([]string, len(hits))
	for i, s := range hits {
		lines[i] = fmt.Sprintf("%s [%s]: %s", s.Name, s.Source, jscompat.Cut(s.Description, 200))
	}
	return strings.Join(lines, "\n")
}

// LoadTool is the result of the load_skill tool.
func (r *Registry) LoadTool(name, args string) (string, error) {
	if s, ok := r.Get(name); ok {
		return r.Render(s, args)
	}
	hits := r.Search(name, 5)
	if len(hits) == 0 {
		return "", fmt.Errorf("Unknown skill '%s'. No similar skills found.", name)
	}
	near := make([]string, len(hits))
	for i, s := range hits {
		near[i] = fmt.Sprintf("%s (%s)", s.Name, jscompat.Cut(s.Description, 80))
	}
	return "", fmt.Errorf("Unknown skill '%s'. Closest matches: %s. Call load_skill again with one of these names.", name, strings.Join(near, "; "))
}
