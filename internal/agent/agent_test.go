package agent

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

func val(s string) *jscompat.Value {
	v, err := jscompat.Parse([]byte(s))
	if err != nil {
		panic(err)
	}
	return v
}

func stream(parts ...any) iter.Seq2[*jscompat.Value, error] {
	return func(yield func(*jscompat.Value, error) bool) {
		for _, p := range parts {
			if err, ok := p.(error); ok {
				yield(nil, err)
				return
			}
			if !yield(val(p.(string)), nil) {
				return
			}
		}
	}
}

const (
	final   = `{"message":{"content":"ok"},"prompt_eval_count":5,"eval_count":2,"done":true}`
	partial = `{"message":{"content":"half"}}`
	use     = `{"message":{"tool_calls":[{"function":{"name":"read_file","arguments":{"path":"a"}}}]}}`
)

func fixture(t *testing.T) *Agent {
	t.Helper()
	return New(Config{Dir: t.TempDir(), System: "system", MaxTurns: 1, NumCtx: 16384, Threshold: 12000, Model: "fixture",
		Tools: []Tool{{Name: "read_file", Parameters: val(`{"type":"object","required":["path"],"properties":{"path":{"type":"string"}}}`)}}})
}

func TestRetry(t *testing.T) {
	a := fixture(t)
	a.Think = val("true")
	rounds := 0
	a.Chat = func(_ context.Context, r ollama.Request) iter.Seq2[*jscompat.Value, error] {
		rounds++
		if len(r.Messages) != 2 || r.Messages[1].Get("content").Text() != "web\n\n사용자 요청\nask" {
			t.Fatal("retry changed history")
		}
		switch rounds {
		case 1:
			if len(r.Tools) != 1 {
				t.Fatal("missing tools")
			}
			return stream(&ollama.Error{Status: 400, Body: "model does not support tools"})
		case 2:
			if len(r.Tools) != 0 || r.Think == nil {
				t.Fatal("retry settings")
			}
			return stream(&ollama.Error{Status: 400, Body: "model does not support thinking"})
		}
		if len(r.Tools) != 0 || r.Think != nil {
			t.Fatal("retry did not disable unsupported options")
		}
		return stream(final)
	}
	stop, err := a.Run(t.Context(), "ask", "web")
	if err != nil || stop != "" || rounds != 3 || len(a.Messages) != 3 || a.Messages[1].Get("content").Text() != "ask" || a.Stats.Input != 5 || a.Stats.Output != 2 || a.Stats.Turns != 1 {
		t.Fatal(stop, err, rounds, a.Stats)
	}
}

func TestReconnect(t *testing.T) {
	for _, tc := range []struct {
		name, first, msg string
		want             int
	}{
		{"early", "", "ECONNRESET", 2}, {"partial", partial, "ECONNRESET", 1}, {"call", use, "EPIPE", 1}, {"done", final, "socket hang up", 1}, {"quota", "", "429 ECONNRESET", 1}, {"auth", "", "401 EPIPE", 1}, {"other", "", "500", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := fixture(t)
			a.Interactive = true
			n := 0
			a.Chat = func(context.Context, ollama.Request) iter.Seq2[*jscompat.Value, error] {
				n++
				err := errors.New(tc.msg)
				if tc.first != "" {
					return stream(tc.first, err)
				}
				return stream(err)
			}
			if _, err := a.Run(t.Context(), "a", ""); err == nil || n != tc.want || len(a.Messages) != 1 {
				t.Fatal(n, err, len(a.Messages))
			}
		})
	}
}

func TestSummarizeAndContinue(t *testing.T) {
	a := fixture(t)
	a.MaxTurns = 2
	a.Conversation.Threshold = 120
	large := strings.Repeat("word ", 70)
	a.Execute = func(context.Context, string, *jscompat.Value) Outcome { return Outcome{Text: large} }
	n := 0
	var printed string
	a.Emit = func(kind, s string) {
		if kind == "text" {
			printed += s
		}
	}
	a.Chat = func(_ context.Context, r ollama.Request) iter.Seq2[*jscompat.Value, error] {
		n++
		switch n {
		case 1:
			return stream(use, `{"done":true}`)
		case 2:
			if len(r.Tools) != 0 || r.Options.Get("num_predict") == nil {
				t.Fatal("summary may not call tools")
			}
			return stream(`{"message":{"content":"note"},"done":true}`)
		case 3:
			if len(r.Messages) != 4 || !strings.Contains(r.Messages[3].Get("content").Text(), "note") || r.Messages[3].Get("toolSummary") != nil {
				t.Fatal("summary not sent")
			}
		}
		return stream(final)
	}
	if stop, err := a.Run(t.Context(), "read", ""); stop != "" || err != nil || n != 3 || printed != "ok" {
		t.Fatal(stop, err, n, printed)
	}
	if a.Messages[3].Get("content").Text() != large {
		t.Fatal("original overwritten")
	}
	if stop, err := a.Run(t.Context(), "continue", ""); stop != "" || err != nil || n != 4 || a.Stats.Turns != 2 {
		t.Fatal(stop, err, n)
	}
}

func TestWarm(t *testing.T) {
	a := fixture(t)
	a.Options = val(`{"temperature":0.2}`)
	n := 0
	a.Chat = func(_ context.Context, r ollama.Request) iter.Seq2[*jscompat.Value, error] {
		n++
		limit, _ := r.Options.Get("num_predict").Num()
		if !r.Whole || len(r.Messages) != 2 || r.Messages[1].Get("content").Text() != "." || limit != 1 || len(r.Tools) != 1 {
			t.Fatal("warm request")
		}
		return stream(final)
	}
	if sent, err := a.Warm(t.Context()); !sent || err != nil || n != 1 || a.Stats.Input != 0 || len(a.Messages) != 1 || a.Options.Get("num_predict") != nil {
		t.Fatal(sent, err, n)
	}
	a.Conversation.NumCtx = 1
	if sent, err := a.Warm(t.Context()); sent || err != nil || n != 1 {
		t.Fatal("large context", err)
	}
	a.Conversation.NumCtx = 16384
	a.Conversation.Threshold = 5
	a.Messages = append(a.Messages, message("tool", "long result"))
	if sent, err := a.Warm(t.Context()); sent || err != nil || n != 1 {
		t.Fatal("unsummarized result", err)
	}
}

// Match the model-facing part of go run ./scripts chat-test. Keyboard input is
// represented by Pending operations, with no background worker or renderer.
func TestQueuedInterruption(t *testing.T) {
	for _, key := range []string{"Tab", "Esc", "Ctrl+X"} {
		t.Run(key, func(t *testing.T) {
			a := fixture(t)
			var pending convo.Pending
			var output strings.Builder
			a.Emit = func(kind, s string) {
				if kind == "text" {
					output.WriteString(s)
				}
			}
			n := 0
			second, cancel := context.WithCancel(t.Context())
			defer cancel()
			a.Chat = func(_ context.Context, r ollama.Request) iter.Seq2[*jscompat.Value, error] {
				n++
				last := r.Messages[len(r.Messages)-1].Get("content").Text()
				switch n {
				case 1:
					if last != "context\n\n사용자 요청\nfirst" {
						t.Fatal(last)
					}
					return func(yield func(*jscompat.Value, error) bool) {
						if !yield(val(`{"message":{"thinking":"hidden"}}`), nil) {
							return
						}
						for i := 0; i < 60; i++ {
							if !yield(val(`{"message":{"content":"line\n"}}`), nil) {
								return
							}
						}
						pending.Items = append(pending.Items, "next")
						yield(val(final), nil)
					}
				case 2:
					if last != "next" {
						t.Fatal(last)
					}
					pending.Items = append(pending.Items, "later")
					switch key {
					case "Tab":
						pending.Items = append([]string{"priority"}, pending.Items...)
						pending.Stop(convo.StopPriority)
					case "Esc":
						pending.Stop(convo.StopPause)
					case "Ctrl+X":
						pending.Stop(convo.StopAll)
					}
					cancel()
					return stream(partial, final)
				default:
					if last != "priority" {
						t.Fatal(last)
					}
					return stream(final)
				}
			}
			if _, err := a.Run(t.Context(), "first", "context"); err != nil {
				t.Fatal(err)
			}
			next, ok := pending.Take()
			if !ok {
				t.Fatal("missing queued item")
			}
			if _, err := a.Run(second, next, ""); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if got := output.String(); got != strings.Repeat("line\n", 60)+"ok" {
				t.Fatal("unexpected text", got)
			}
			next, ok = pending.Take()
			if key == "Tab" {
				if !ok || next != "priority" {
					t.Fatal(next)
				}
				if _, err := a.Run(t.Context(), next, ""); err != nil || n != 3 {
					t.Fatal(err, n)
				}
			} else if ok || n != 2 {
				t.Fatal(next, n)
			}
			if key == "Esc" && (!pending.Paused || len(pending.Items) != 1) {
				t.Fatal(pending)
			}
			if key == "Ctrl+X" && len(pending.Items) != 0 {
				t.Fatal(pending)
			}
		})
	}
}

func TestCancellation(t *testing.T) {
	for _, duringTool := range []bool{false, true} {
		t.Run(fmt.Sprint(duringTool), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a := fixture(t)
			var text string
			a.Emit = func(kind, s string) {
				if kind == "text" {
					text += s
					if !duringTool {
						cancel()
					}
				}
			}
			a.Chat = func(context.Context, ollama.Request) iter.Seq2[*jscompat.Value, error] {
				return stream(partial, use, use, final)
			}
			calls := 0
			a.Execute = func(context.Context, string, *jscompat.Value) Outcome { calls++; cancel(); return Outcome{Text: "one"} }
			_, err := a.Run(ctx, "a", "")
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if duringTool {
				if calls != 1 || len(a.Messages) != 5 || a.Messages[3].Get("content").Text() != "one" || !strings.Contains(a.Messages[4].Get("content").Text(), "Interrupted") {
					t.Fatal("incomplete batch", calls, len(a.Messages))
				}
			} else if calls != 0 || text != "half" || len(a.Messages) != 3 || a.Messages[2].Get("content").Text() != "half" {
				t.Fatal("late event", calls, text, len(a.Messages))
			}
			before := len(a.Messages)
			if _, err = a.Run(ctx, "late", ""); !errors.Is(err, context.Canceled) || len(a.Messages) != before {
				t.Fatal("cancelled request mutated history")
			}
		})
	}
}
