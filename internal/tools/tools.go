package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/qqqqdh/ollacode/internal/permission"
)

// Output is what a tool returns to the model. Only run_shell reports Failed.
type Output struct {
	Text   string
	Shell  bool
	Failed bool
}

// Edit is a proposed file change. Before is nil when the file does not exist yet.
type Edit struct {
	Path   string
	Before *string
	After  string
	Count  int
}

// Prepared is a checked call that has not run yet.
type Prepared struct {
	Edit *Edit
	Run  func(context.Context) (Output, error)
}

// ArgError reports arguments that do not fit the tool.
type ArgError struct{ Tool string }

func (e *ArgError) Error() string { return e.Tool + " 인자 형식 오류" }

type args struct {
	Path       *string  `json:"path"`
	Content    *string  `json:"content"`
	Old        *string  `json:"old_string"`
	New        *string  `json:"new_string"`
	ReplaceAll bool     `json:"replace_all"`
	Pattern    *string  `json:"pattern"`
	IgnoreCase bool     `json:"ignore_case"`
	Command    *string  `json:"command"`
	TimeoutMS  *float64 `json:"timeout_ms"`
}

func (a args) path() string {
	if a.Path == nil {
		return "."
	}
	return *a.Path
}

type tool struct {
	readOnly, edits bool
	prepare         func(cwd string, a args, fast bool) (*Prepared, error)
}

var builtin = map[string]tool{
	"read_file":  {readOnly: true},
	"list_dir":   {readOnly: true, prepare: listDir},
	"glob":       {readOnly: true, prepare: glob},
	"grep":       {readOnly: true, prepare: grep},
	"write_file": {edits: true, prepare: writeFile},
	"edit_file":  {edits: true, prepare: editFile},
	"run_shell":  {prepare: runShell},
}

func Names() []string {
	var out []string
	for name := range builtin {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Describe fills in what Ollacode knows about its own tool.
func Describe(name string) (r permission.Request, ok bool) {
	t, ok := builtin[name]
	return permission.Request{Tool: name, ReadOnly: t.readOnly, Edits: t.edits}, ok
}

// Prepare checks the call and computes edits without changing anything.
func Prepare(name, cwd string, raw json.RawMessage, fast bool) (*Prepared, error) {
	if name == "read_file" {
		a, err := ParseRead(raw)
		if err != nil {
			return nil, err
		}
		if err := CheckRead(cwd, a); err != nil {
			return nil, err
		}
		return &Prepared{Run: func(ctx context.Context) (Output, error) {
			text, err := ReadFile(ctx, cwd, a, fast)
			return Output{Text: text}, err
		}}, nil
	}
	var a args
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, &ArgError{name}
	}
	t, ok := builtin[name]
	if !ok {
		return nil, errors.New("코어가 지원하지 않는 도구 " + name)
	}
	return t.prepare(cwd, a, fast)
}
