package agent

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type progress struct {
	reads, discoveries, failures map[string]bool
	failed, stalled              int
	deferred                     bool
}

func newProgress() *progress {
	return &progress{reads: make(map[string]bool), discoveries: make(map[string]bool), failures: make(map[string]bool)}
}

func remember(set map[string]bool, name string, input any, result string) bool {
	b, _ := json.Marshal([]any{name, input, result})
	key := string(b)
	fresh := !set[key]
	set[key] = true
	return fresh
}

func (p *progress) record(dir, name string, args *jscompat.Value, out Outcome, turn int) (progressed, newFailure bool) {
	if out.Failed {
		var input any
		if name == "read_file" {
			path := args.Get("path").Text()
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			input = filepath.Clean(path)
		} else {
			// Object key order does not distinguish two failed calls.
			_ = args.Decode(&input)
		}
		return false, remember(p.failures, name, input, out.Text)
	}
	switch name {
	case "read_file", "list_dir", "grep", "glob":
		return remember(p.reads, name, args, out.Text) || turn < 5, false
	case "mcp_search_tools", "mcp_get_tool_schema":
		query := args.Get("query")
		if query.Kind() == jscompat.Null {
			query = args.Get("name")
		}
		return remember(p.discoveries, name, []*jscompat.Value{query, args.Get("limit")}, out.Text), false
	default:
		clear(p.reads)
		clear(p.discoveries)
		return true, false
	}
}

func (a *Agent) batch(ctx context.Context, p *progress, reply *jscompat.Value, calls []*jscompat.Value, turn int) (string, error) {
	problems := make([]string, len(calls))
	reading := false
	for i, raw := range calls {
		calls[i], problems[i] = convo.ParseToolCall(raw)
		if calls[i].Get("function").Get("name").Text() == "read_file" {
			reading = true
		}
	}
	_ = reply.Set("tool_calls", jscompat.NewArray(calls...))
	var last string
	progressed, fresh := false, false
	for i, call := range calls {
		fn := call.Get("function")
		name, args := fn.Get("name").Text(), fn.Get("arguments")
		last = name
		problem := problems[i]
		if problem == "" && ctx.Err() == nil {
			if len(a.definitions) == 0 {
				problem = "No tools available."
			} else {
				problem = convo.ToolInputError(name, args, a.handlers, a.Resolve)
			}
		}
		if a.edits[name] {
			p.deferred = reading && a.Restricted
			if p.deferred && problem == "" {
				problem = "Read before writing. Check the read_file result and retry your edit in a separate round."
			}
		}
		var result string
		switch {
		case ctx.Err() != nil:
			// Close the remaining call/result pairs without invoking another tool.
			result = "ERROR: Interrupted by user"
		case problem != "":
			result = "ERROR: " + problem
			a.Emit("warning", "  ⎿ "+name+" 호출 오류: "+problem)
		case a.Execute == nil:
			result = "ERROR: No tool executor configured."
		default:
			out := a.Execute(ctx, name, args.Clone())
			result = out.Text
			ok, newFailure := p.record(a.Dir, name, args, out, turn)
			progressed = progressed || ok
			fresh = fresh || newFailure
		}
		m := message("tool", result)
		_ = m.Set("tool_name", name)
		a.Messages = append(a.Messages, m)
	}
	if ctx.Err() != nil {
		return last, ctx.Err()
	}
	if progressed {
		p.stalled, p.failed = 0, 0
		clear(p.failures)
	} else {
		p.failed++
		if p.failed == 2 {
			m := a.Messages[len(a.Messages)-1]
			_ = m.Set("content", m.Get("content").Text()+"\n[Ollacode] No progress. Check the project root, tool schema or prior results. Change strategy instead of repeating the same operation.")
		}
		if fresh {
			p.stalled = 0
		}
		p.stalled++
	}
	return last, nil
}
