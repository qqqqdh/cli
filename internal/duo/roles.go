// Package duo lets two models plan a change together, edit separate files and review
// each other's work.
package duo

import (
	"errors"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Participant is a provider with an optional model.
type Participant struct{ Provider, Model string }

// RolePattern matches a role: a provider with an optional model, or ollama/model.
const RolePattern = `^(?:ollama/[a-zA-Z0-9][a-zA-Z0-9_.:/-]*|(?:codex|claude|antigravity)(?:/[a-zA-Z0-9][a-zA-Z0-9_.:/-]*)?)$`

var (
	selector   = regexp.MustCompile(RolePattern)
	roleOption = regexp.MustCompile(`^--(?:architect|reviewer)\b`)
	option     = regexp.MustCompile(`^--(architect|reviewer)[` + jscompat.Space + `]+([^` + jscompat.Space + `]+)(?:[` + jscompat.Space + `]+|$)`)
	newline    = regexp.MustCompile(`\r?\n`)
)

// ParseRole reads codex, claude/model or ollama/model:tag.
func ParseRole(s string) (Participant, error) {
	if len(s) > 200 || !selector.MatchString(s) {
		return Participant{}, errors.New("Duo 역할에는 " + strings.Join(provider.Names[1:], ", ") + " 또는 ollama/모델명을 입력하세요.")
	}
	name, model, _ := strings.Cut(s, "/")
	return Participant{name, model}, nil
}

// ParseCommand reads the text after /duo and returns the arguments of Run.
func ParseCommand(arg string) (name string, input *jscompat.Value, err error) {
	arg = jscompat.Trim(arg)
	goal := ""
	for _, mode := range []string{"plan", "sprint"} {
		if rest, ok := strings.CutPrefix(arg, mode); ok && jscompat.Trim(rest) != rest {
			name, goal = "duo_"+mode, jscompat.Trim(rest)
		}
	}
	if goal == "" {
		return "", nil, errors.New("사용법: /duo plan|sprint [--architect 역할] [--reviewer 역할] 요청")
	}
	input = jscompat.NewObject()
	for roleOption.MatchString(goal) {
		m := option.FindStringSubmatch(goal)
		if m == nil || input.Get(m[1]) != nil {
			return "", nil, errors.New("Duo 역할 옵션과 모델명을 확인하세요.")
		}
		if _, err := ParseRole(m[2]); err != nil {
			return "", nil, err
		}
		_ = input.Set(m[1], m[2])
		goal = goal[len(m[0]):]
	}
	if goal == "" {
		return "", nil, errors.New("Duo에 전달할 작업 요청이 필요합니다.")
	}
	return name, input, input.Set("goal", goal)
}

// assignedFiles reads the last DUO_FILES line. The lists are never nil.
func assignedFiles(report string) (map[string][]string, error) {
	var files *jscompat.Value
	for _, line := range newline.Split(report, -1) {
		if rest, ok := strings.CutPrefix(jscompat.Trim(line), "DUO_FILES:"); ok {
			files, _ = jscompat.Parse([]byte(rest))
		}
	}
	out := map[string][]string{}
	for _, role := range []string{"architect", "reviewer"} {
		list := files.Get(role)
		if list.Kind() != jscompat.Array || len(list.Items()) > 128 || slices.ContainsFunc(list.Items(), badPath) {
			return nil, errors.New("계획 리뷰에서 역할별 상대 파일 경로(DUO_FILES)를 확인할 수 없습니다.")
		}
		out[role] = []string{}
		for _, p := range list.Items() {
			out[role] = append(out[role], p.Text())
		}
	}
	return out, nil
}

func badPath(p *jscompat.Value) bool {
	s := p.Text()
	return p.Kind() != jscompat.String || s == "" || strings.ContainsAny(s, `\:*?`) ||
		slices.ContainsFunc(strings.Split(strings.TrimSuffix(s, "/"), "/"), func(part string) bool { return part == "" || part == "." || part == ".." })
}

// owns reports whether a file is on the list. An entry with a trailing slash is a folder.
func owns(list []string, file string) bool {
	fold := func(s string) string {
		if runtime.GOOS == "windows" {
			return jscompat.Lower(s)
		}
		return s
	}
	file = fold(strings.ReplaceAll(file, `\`, "/"))
	return slices.ContainsFunc(list, func(p string) bool {
		p = fold(p)
		return p == file || strings.HasSuffix(p, "/") && strings.HasPrefix(file, p)
	})
}
