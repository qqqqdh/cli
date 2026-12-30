package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/tools"
	"github.com/rivo/uniseg"
)

// Only the active worker edits. The UI can undo only after it has drained.
type editor struct {
	turnStart, rewindAt int
	auto                bool
	home                config.Home
	dir, file           string
	last                *agent.Turn
	before, after       string
}

func editTools(file string) []agent.Tool {
	var out []agent.Tool
	for _, d := range []struct {
		name, description string
		fields            []string
	}{
		{"edit_file", "Replace one unique exact match in %q after confirmation.", []string{"path", "old_string", "new_string"}},
		{"write_file", "Replace the entire existing file %q after confirmation.", []string{"path", "content"}},
	} {
		props := make(map[string]any)
		for _, key := range d.fields {
			props[key] = map[string]string{"type": "string"}
		}
		schema, _ := jscompat.From(map[string]any{"type": "object", "properties": props, "required": d.fields, "additionalProperties": false})
		out = append(out, agent.Tool{Name: d.name, Description: fmt.Sprintf(d.description, file), Parameters: schema, Edits: true})
	}
	return out
}

func (e *editor) check(name string) error {
	policy, err := e.home.Policy("ollama")
	if err != nil {
		return err
	}
	if err := allowedFile(policy, e.dir, e.file); err != nil {
		return err
	}
	req, ok := tools.Describe(name)
	if !ok || !req.Edits || policy.Denied("edit") {
		return errors.New("편집이 허용되지 않았습니다.")
	}
	req.Provider, req.Restricted = "ollama", true
	if d := permission.Decide(req, policy, false); d.Kind == permission.Deny {
		return errors.New(d.Reason)
	}
	return nil
}

func (e *editor) prepare(name string, args *jscompat.Value) (*tools.Prepared, error) {
	bad := errors.New("지정한 파일과 편집 인수를 확인하세요.")
	if e.file == "" || args.Get("path").Text() != e.file {
		return nil, bad
	}
	// Only pass the exact schema keys to the case-insensitive JSON decoder.
	switch name {
	case "edit_file":
		if len(args.Keys()) != 3 || args.Get("old_string").Kind() != jscompat.String || args.Get("new_string").Kind() != jscompat.String {
			return nil, bad
		}
	case "write_file":
		if len(args.Keys()) != 2 || args.Get("content").Kind() != jscompat.String {
			return nil, bad
		}
	default:
		return nil, bad
	}
	if err := e.check(name); err != nil {
		return nil, err
	}
	plan, err := tools.Prepare(name, e.dir, args.Bytes(), false)
	if err != nil {
		return nil, err
	}
	change := plan.Edit
	if change.Before == nil || len(change.After) > 4<<20 || strings.ContainsRune(change.After, 0) {
		return nil, errors.New("기존 텍스트 파일만 편집할 수 있습니다 (최대 4 MiB).")
	}
	return plan, nil
}

type approval struct {
	turn                *agent.Turn
	file, before, after string
	answer              chan bool
	confirm             bool // a yes/no question, not a file diff
}

func (e *editor) executor(turn *agent.Turn, send func(tea.Msg)) func(context.Context, string, *jscompat.Value) agent.Outcome {
	read := reader(e.home, e.dir, e.file)
	return func(ctx context.Context, name string, args *jscompat.Value) agent.Outcome {
		if name == "read_file" {
			return read(ctx, name, args)
		}
		fail := func(s string) agent.Outcome { return agent.Outcome{Failed: true, Text: "ERROR: " + s} }
		plan, err := e.prepare(name, args)
		if err != nil {
			return fail(err.Error())
		}
		before, after := *plan.Edit.Before, plan.Edit.After
		if before == after {
			return fail("변경 내용이 없습니다.")
		}
		if e.last == turn && before != e.after {
			return fail("같은 요청을 처리하는 동안 외부에서 파일이 변경되었습니다.")
		}
		if !e.auto {
			req := &approval{turn, e.file, before, after, make(chan bool, 1), false}
			send(req)
			select {
			case <-ctx.Done():
				return fail(ctx.Err().Error())
			case yes := <-req.answer:
				if !yes {
					return fail("사용자가 편집을 거부했습니다.")
				}
			}
		}
		if err := e.check(name); err != nil {
			return fail(err.Error())
		}
		out, err := plan.Run(ctx)
		if err != nil {
			return fail(err.Error())
		}
		// A cancellation after the write must not lose the undo record.
		if e.last != turn {
			e.rewindAt = e.turnStart
			e.before, e.last = before, turn
		}
		e.after = after
		return agent.Outcome{Text: out.Text}
	}
}

func (e *editor) clear() { e.last, e.before, e.after = nil, "", "" }

func (e *editor) undo(ctx context.Context) error {
	if e == nil || e.last == nil {
		return errors.New("되돌릴 편집이 없습니다.")
	}
	args, _ := jscompat.From(map[string]string{"path": e.file, "content": e.before})
	plan, err := e.prepare("write_file", args)
	if err != nil {
		return err
	}
	if *plan.Edit.Before != e.after {
		return errors.New("외부 변경이 있어 되돌릴 수 없습니다.")
	}
	if _, err := plan.Run(ctx); err != nil {
		return err
	}
	e.clear()
	return nil
}

// Leave out only complete unchanged lines. Quote terminal control sequences
// while keeping Korean and other printable text readable.
func (m *chat) layoutApproval() {
	req := m.dialog
	if req == nil {
		return
	}
	m.page = 0
	if req.confirm {
		m.preview = confirmLines(req.file, req.after, m.width)
		return
	}
	m.preview = editLines(req.file, req.before, req.after, m.width)
}

// Show a confirmation as readable lines. Labels and values can come from
// other applications, so escape every non-printable rune instead of quoting the whole body.
func confirmLines(label, body string, cols int) []string {
	lines := []string{"확인 · " + safeText(label)}
	for _, s := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		lines = append(lines, safeText(s))
	}
	return wrapCode(lines, cols-1)
}

func safeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strconv.IsPrint(r) {
			b.WriteRune(r)
			continue
		}
		q := strconv.QuoteRuneToASCII(r)
		b.WriteString(q[1 : len(q)-1])
	}
	return b.String()
}

func editLines(file, before, after string, cols int) []string {
	line := 1
	for {
		x, b, ok := strings.Cut(before, "\n")
		y, a, found := strings.Cut(after, "\n")
		if !ok || !found || x != y {
			break
		}
		before, after = b, a
		line++
	}
	i, j := len(before), len(after)
	endB, endA := i, j
	for i > 0 && j > 0 && before[i-1] == after[j-1] {
		i--
		j--
		if before[i] == '\n' {
			endB, endA = i+1, j+1
		}
	}

	return wrapCode([]string{
		fmt.Sprintf("파일 %s · %d행부터", strconv.Quote(file), line),
		"변경 전 " + strconv.Quote(before[:endB]),
		"변경 후 " + strconv.Quote(after[:endA]),
	}, cols-1)
}

func wrapCode(lines []string, columns int) []string {
	var rows []string
	for _, s := range lines {
		g := uniseg.NewGraphemes(s)
		start, width := 0, 0
		for g.Next() {
			if width > 0 && width+g.Width() > max(2, columns) {
				pos, _ := g.Positions()
				rows = append(rows, s[start:pos])
				start, width = pos, 0
			}
			width += g.Width()
		}
		rows = append(rows, s[start:])
	}
	return rows
}

func (m *chat) lastPage() int { return (len(m.preview) - 1) / max(1, m.rows) }

func (m *chat) reviewView() tea.View {
	rows := max(1, m.rows)
	first := m.page * rows
	body := strings.Join(m.preview[first:min(first+rows, len(m.preview))], "\n")
	title := "편집 승인"
	if m.dialog != nil && m.dialog.confirm {
		title = "승인 요청"
	}
	return tea.NewView(fmt.Sprintf("%s · %d/%d · PgUp/PgDn\n%s\nCtrl+Y 승인 · Enter/Ctrl+N 거부 · Esc 중단", title, m.page+1, m.lastPage()+1, body))
}

func (m *chat) showApproval(req *approval) {
	if !m.turns.Accepts(req.turn) || m.dialog != nil {
		req.answer <- false
		return
	}
	m.dialog = req
	m.layoutApproval()
}

func (m *chat) answer(yes bool) {
	if m.dialog != nil {
		m.dialog.answer <- yes && m.turns.Accepts(m.dialog.turn)
		m.dialog, m.preview = nil, nil
	}
}
