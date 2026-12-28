package main

import (
	"context"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

func TestLongPasteDraft(t *testing.T) {
	m := &chat{ctx: t.Context(), width: 100}
	paste := strings.Repeat("가나다라마바사아자차\n", 1000) + "끝문장"
	m.Update(tea.PasteMsg{Content: strings.ReplaceAll(paste, "\n", "\x00\n")})
	if view := m.View().Content; !strings.Contains(view, "끝문장│") || len(view) > 2048 {
		t.Fatalf("unexpected draft view length %d", len(view))
	}
	m.cursor -= 3
	m.insert("🙂")
	if string(m.draft) != strings.TrimSuffix(paste, "끝문장")+"🙂끝문장" || !strings.Contains(m.View().Content, "🙂│끝문장") {
		t.Fatal("long paste lost text or cursor position")
	}
}

func TestChatNarrowHints(t *testing.T) {
	m := &chat{ctx: t.Context()}
	for _, width := range []int{104, 60, 40, 104} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 22})
		view := m.View().Content
		if !strings.Contains(view, "Ctrl+D") {
			t.Fatal(view)
		}
		for line := range strings.SplitSeq(view, "\n") {
			if ui.Width(line) >= width {
				t.Fatal(width, line)
			}
		}
	}
}

func TestChatEventLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	started := make(chan string, 3)
	m := &chat{ctx: ctx, ask: func(turn *agent.Turn, emit func(string, string)) (string, error) {
		started <- turn.Text
		emit("text", turn.Text)
		<-turn.Context.Done()
		emit("text", "late")
		return "", turn.Context.Err()
	}}
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	m.send = p.Send
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	send := func(text string, k rune) {
		p.Send(tea.PasteMsg{Content: text})
		p.Send(tea.KeyPressMsg{Code: k})
	}
	expect := func(text string) {
		t.Helper()
		select {
		case got := <-started:
			if got != text {
				t.Fatalf("got %q, want %q", got, text)
			}
		case err := <-done:
			t.Fatal("program ended", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	send("first", tea.KeyEnter)
	expect("first")
	send("held", tea.KeyEnter)
	p.Send(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	send("priority", tea.KeyTab)
	expect("priority")
	p.Send(tea.KeyPressMsg{Code: tea.KeyEsc})
	send("/pending resume", tea.KeyEnter)
	expect("held")
	p.Send(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if m.current != nil || strings.Contains(m.transcript, "late") {
		t.Fatal("worker not drained")
	}
}

func TestChatKeys(t *testing.T) {
	m := &chat{ctx: t.Context()}
	press := func(code rune, mod tea.KeyMod) { m.Update(tea.KeyPressMsg{Code: code, Mod: mod}) }
	typeLine := func(s string, k rune) { m.Update(tea.PasteMsg{Content: s}); press(k, 0) }
	typeLine("first", tea.KeyEnter)
	first := m.current
	typeLine("second", tea.KeyEnter)
	press('p', tea.ModCtrl)
	if !m.turns.Paused || !m.turns.Accepts(first) {
		t.Fatal("pause")
	}
	typeLine("urgent", tea.KeyTab)
	if m.turns.Accepts(first) {
		t.Fatal("tab did not interrupt")
	}
	m.Update(output{first, "text", "late"})
	m.Update(completed{turn: first})
	urgent := m.current
	if urgent == nil || urgent.Text != "urgent" || strings.Contains(m.transcript, "late") {
		t.Fatal("late event", m.transcript)
	}
	m.Update(output{first, "text", "late"})
	m.Update(output{urgent, "text", "ok"})
	m.Update(tea.PasteMsg{Content: "abc"})
	press(tea.KeyLeft, 0)
	press(tea.KeyEsc, 0)
	m.Update(completed{turn: urgent})
	if m.current != nil || !m.turns.Paused || len(m.turns.Items) != 1 || !strings.Contains(m.transcript, "ok") || strings.Contains(m.transcript, "late") {
		t.Fatal("bad completion")
	}
	m.Update(tea.KeyPressMsg{Code: 'X', Text: "X"})
	if string(m.draft) != "abXc" {
		t.Fatal(string(m.draft))
	}
	press('u', tea.ModCtrl)
	typeLine("/pending resume", tea.KeyEnter)
	if m.current == nil || m.current.Text != "second" {
		t.Fatal("resume")
	}
	typeLine("third", tea.KeyEnter)
	press('x', tea.ModCtrl)
	if len(m.turns.Items) != 0 || m.turns.Accepts(m.current) {
		t.Fatal("cancel all")
	}
	m.Update(completed{turn: m.current})
	if m.current != nil {
		t.Fatal("not idle")
	}
}

func TestReadEarlierAnswer(t *testing.T) {
	m := &chat{ctx: t.Context(), transcript: "first\n" + strings.Repeat("line\n", 7) + "last"}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	if strings.Contains(m.View().Content, "first") || !strings.Contains(m.View().Content, "last") {
		t.Fatal("not at end")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if !strings.Contains(m.View().Content, "first") {
		t.Fatal("cannot review earlier text")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if !strings.Contains(m.View().Content, "last") {
		t.Fatal("did not return to end")
	}
}

func TestScrollbackLimit(t *testing.T) {
	m := &chat{top: 5, reviewing: true}
	m.setTranscript("first\nsecond\n" + strings.Repeat("글\n", 5999) + "last")
	if m.top != 3 || strings.Count(m.transcript, "\n") != 5999 || !strings.HasSuffix(m.transcript, "last") {
		t.Fatal("scroll position or line limit")
	}
	full := strings.Repeat("😀", 500000)
	m.setTranscript(full + "\n")
	if m.transcript != full+"\n" {
		t.Fatal("exact UTF-16 boundary")
	}
	m.setTranscript(m.transcript + "끝")
	if m.transcript != "끝" {
		t.Fatal("old line retained")
	}
}

func TestChatSoak(t *testing.T) {
	raw := os.Getenv("OLLACODE_SOAK_TURNS")
	if raw == "" {
		t.Skip("set OLLACODE_SOAK_TURNS for the native chat replay")
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 10 {
		t.Fatal("invalid turn count")
	}
	m := &chat{ctx: t.Context(), ask: func(turn *agent.Turn, emit func(string, string)) (string, error) {
		emit("text", "응답 "+turn.Text)
		return "", nil
	}}
	m.send = func(msg tea.Msg) { m.Update(msg) }
	for i := 1; i <= n; i++ {
		input := "작업 " + strconv.Itoa(i)
		m.Update(tea.PasteMsg{Content: input})
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if cmd == nil {
			t.Fatal("missing turn", i)
		}
		_, next := m.Update(cmd())
		if next != nil || m.current != nil || len(m.turns.Items) > 0 || !strings.HasSuffix(m.transcript, "응답 "+input) {
			t.Fatal("unfinished turn", i)
		}
		if i%1000 == 0 || i == n {
			lines := strings.Count(m.transcript, "\n") + 1
			if lines > 6000 {
				t.Fatal("line limit", lines)
			}
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			t.Logf("turn=%d lines=%d pending=%d heap=%d goroutines=%d", i, lines, len(m.turns.Items), stats.HeapAlloc, runtime.NumGoroutine())
		}
	}
}

func TestChatModel(t *testing.T) {
	m := &chat{ctx: t.Context(), ask: func(turn *agent.Turn, emit func(string, string)) (string, error) {
		emit("text", "answer")
		return "", nil
	}}
	m.send = func(msg tea.Msg) { m.Update(msg) }
	m.Update(tea.PasteMsg{Content: "ask"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("missing model command")
	}
	m.Update(tea.PasteMsg{Content: "second"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	_, next := m.Update(cmd())
	if next == nil || !strings.Contains(m.transcript, "answer") {
		t.Fatal("queued turn erased the preceding response")
	}
	m.Update(next())
	if m.current != nil || strings.Count(m.transcript, "answer") != 2 {
		t.Fatal(m.transcript)
	}
}
