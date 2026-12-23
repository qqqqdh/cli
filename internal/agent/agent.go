// Package agent runs one user's request at a time over a conversation.
// The caller supplies the model and an executor that enforces permissions.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"regexp"
	"strings"
	"syscall"

	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  *jscompat.Value `json:"parameters"`
	Kind        string          `json:"kind"`
	Edits       bool            `json:"edits"`
}

type Outcome struct {
	Text   string
	Failed bool
}

type Config struct {
	Dir, System, Model                             string
	MaxTurns, NumCtx, Threshold                    int
	Restricted, Interactive, Economy, ShowThinking bool
	Think, KeepAlive, Options                      *jscompat.Value
	Tools                                          []Tool
	Ollama                                         *ollama.Client
	Chat                                           func(context.Context, ollama.Request) iter.Seq2[*jscompat.Value, error]
	// Execute must authorize each validated call before performing any action.
	Execute    func(context.Context, string, *jscompat.Value) Outcome
	Resolve    func(string) bool
	Emit       func(kind, text string)
	Disconnect func()
}

type Agent struct {
	convo.Conversation
	Config
	Stats           struct{ Input, Output, Turns int }
	definitions     []*jscompat.Value
	configuredTools []*jscompat.Value
	handlers        map[string]convo.Handler
	edits           map[string]bool
}

func message(role, content string) *jscompat.Value {
	v := jscompat.NewObject()
	_ = v.Set("role", role)
	_ = v.Set("content", content)
	return v
}

func New(c Config) *Agent {
	if c.Chat == nil && c.Ollama != nil {
		c.Chat = c.Ollama.Chat
	}
	if c.Resolve == nil {
		c.Resolve = func(string) bool { return false }
	}
	if c.Emit == nil {
		c.Emit = func(string, string) {}
	}
	a := &Agent{Config: c, handlers: make(map[string]convo.Handler), edits: make(map[string]bool)}
	a.Conversation = convo.Conversation{
		NumCtx: c.NumCtx, Threshold: max(1, min(c.Threshold, c.NumCtx)), Economy: c.Economy,
		Messages: []convo.Message{message("system", c.System)}, Summarize: a.summarize,
	}
	for _, t := range c.Tools {
		if t.Kind == "" {
			t.Kind = "builtin"
		}
		a.handlers[t.Name] = convo.Handler{Kind: t.Kind, Parameters: t.Parameters}
		a.edits[t.Name] = t.Edits || t.Name == "write_file" || t.Name == "edit_file"
		fn := jscompat.NewObject()
		_ = fn.Set("name", t.Name)
		_ = fn.Set("description", t.Description)
		if t.Parameters == nil {
			t.Parameters = jscompat.NewObject()
			_ = t.Parameters.Set("type", "object")
		}
		_ = fn.Set("parameters", t.Parameters)
		def := jscompat.NewObject()
		_ = def.Set("type", "function")
		_ = def.Set("function", fn)
		a.definitions = append(a.definitions, def)
	}
	a.configuredTools = a.definitions
	return a
}

// SelectModel keeps the conversation and resets the tools fallback only when
// switching models. Call between turns, like Warm.
func (a *Agent) SelectModel(model string, window int) {
	if a.Model != model {
		a.Model = model
		a.definitions = a.configuredTools
	}
	a.Config.NumCtx, a.Conversation.NumCtx = window, window
	a.Conversation.Threshold = max(1, min(a.Config.Threshold, window))
	if a.Options.Kind() != jscompat.Object {
		a.Options = jscompat.NewObject()
	} else {
		a.Options = a.Options.Clone()
	}
	_ = a.Options.Set("num_ctx", window)
}

// PreviewCompact returns a proposed summary without committing a checkpoint.
// Only the caller can decide whether a completed result is still wanted.
func (a *Agent) PreviewCompact(ctx context.Context, focus string) (*convo.Compacted, error) {
	c := a.Conversation
	return c.Compact(ctx, a.definitions, focus, len(c.Messages))
}

// Warm sends a single non-streaming token request without adding a turn.
// Like Run, call it serially. A false return means the prompt was skipped.
func (a *Agent) Warm(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if a.Chat == nil {
		return false, errors.New("에이전트 설정 오류")
	}
	msgs := convo.ContextMessages(a.Messages, a.Checkpoint)
	if convo.EstimatedTokens(msgs, a.definitions)*4 >= a.Conversation.NumCtx*3 {
		return false, nil
	}
	for _, m := range msgs {
		if m.Get("role").Text() == "tool" && jscompat.Len(m.Get("content").Text()) > a.Conversation.Threshold {
			return false, nil
		}
	}
	opts := jscompat.NewObject()
	if a.Options.Kind() == jscompat.Object {
		opts = a.Options.Clone()
	}
	_ = opts.Set("num_ctx", a.Conversation.NumCtx)
	_ = opts.Set("num_predict", 1)
	req := ollama.Request{Model: a.Model, Messages: append(msgs, message("user", ".")), Tools: a.definitions, Think: a.Think, KeepAlive: a.KeepAlive, Options: opts, Whole: true}
	for _, err := range a.Chat(ctx, req) {
		if err != nil {
			return true, err
		}
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
	}
	return true, ctx.Err()
}

func (a *Agent) summarize(ctx context.Context, msgs []convo.Message, limit int) (string, bool, error) {
	opts := jscompat.NewObject()
	_ = opts.Set("num_ctx", a.Conversation.NumCtx)
	_ = opts.Set("num_predict", limit)
	_ = opts.Set("temperature", 0)
	request := ollama.Request{Model: a.Model, Messages: msgs, Options: opts, KeepAlive: a.KeepAlive}
	reply, err := a.collect(ctx, request, true)
	return reply.text, reply.done, err
}

type response struct {
	text  string
	calls []*jscompat.Value
	done  bool
}

func (a *Agent) collect(ctx context.Context, r ollama.Request, summary bool) (out response, err error) {
	var text strings.Builder
	defer func() { out.text = text.String() }()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	for chunk, err := range a.Chat(ctx, r) {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			return out, err
		}
		m := chunk.Get("message")
		if thought := m.Get("thinking").Text(); !summary && a.ShowThinking && thought != "" {
			a.Emit("thinking", thought)
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if s := m.Get("content").Text(); s != "" {
			text.WriteString(s)
			if !summary {
				a.Emit("text", s)
			}
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		out.calls = append(out.calls, m.Get("tool_calls").Items()...)
		if chunk.Get("done").Truthy() {
			out.done = true
			in, _ := chunk.Get("prompt_eval_count").Num()
			n, _ := chunk.Get("eval_count").Num()
			a.Stats.Input += int(in)
			a.Stats.Output += int(n)
		}
	}
	return out, ctx.Err()
}

var (
	lost      = regexp.MustCompile(`(?i)ECONNRESET|EPIPE|UND_ERR_SOCKET|세션 종료|socket hang up|connection closed`)
	denied    = regexp.MustCompile(`(?i)401|403|429|login|quota|denied|인증`)
	proseEdit = regexp.MustCompile(`"name"\s*:\s*"(?:write_file|edit_file)"`)
)

func disconnected(err error) bool {
	var oe *ollama.Error
	if errors.As(err, &oe) && oe.Status != 0 {
		return false
	}
	return !denied.MatchString(err.Error()) && (lost.MatchString(err.Error()) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, io.EOF))
}

// request retries only before receiving an answer. A retry never consumes
// a tool round or duplicates a user message.
func (a *Agent) request(ctx context.Context, first bool, web string) (response, error) {
	reconnected := false
	for {
		msgs, err := a.Prepare(ctx, a.definitions)
		if err != nil {
			return response{}, err
		}
		if first && web != "" {
			last := len(msgs) - 1
			msgs[last] = msgs[last].Clone()
			_ = msgs[last].Set("content", web+"\n\n사용자 요청\n"+msgs[last].Get("content").Text())
		}
		a.Emit("busy", a.Model+" 생각 중")
		out, err := a.collect(ctx, ollama.Request{Model: a.Model, Messages: msgs, Tools: a.definitions, Options: a.Options, Think: a.Think, KeepAlive: a.KeepAlive}, false)
		a.Emit("response:end", "")
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err == nil || out.text != "" || len(out.calls) > 0 || out.done {
			return out, err
		}
		switch {
		case a.Interactive && first && !reconnected && disconnected(err):
			reconnected = true
			if a.Disconnect != nil {
				a.Disconnect()
			}
			a.Emit("warning", "연결이 끊어졌습니다. 응답 시작 전이라 1회 다시 연결합니다.")
		case ollama.LacksTools(err) && len(a.definitions) > 0:
			a.definitions = nil
			a.Emit("warning", "⚠ "+a.Model+"은(는) 도구 호출을 지원하지 않습니다. 도구 없이 대화합니다.")
		case ollama.LacksThinking(err) && a.Think != nil:
			a.Think = nil
			a.Emit("warning", "⚠ "+a.Model+"은(는) thinking을 지원하지 않습니다. 끕니다.")
		default:
			return out, err
		}
	}
}

func (a *Agent) stop(reason, text string) (string, error) {
	a.Messages = append(a.Messages, message("assistant", text))
	a.Emit("warning", "⚠ "+text)
	return reason, nil
}

// Run returns "" for a completed request, "limit" or "stalled" for a stop.
// web is transient context: it never becomes part of the transcript.
func (a *Agent) Run(ctx context.Context, text, web string) (string, error) {
	return a.RunInput(ctx, Input{Text: text, Web: web})
}

func (a *Agent) runMessage(ctx context.Context, user *jscompat.Value, web string) (string, error) {
	a.Messages = append(a.Messages, user)
	p := newProgress()
	reminded := false
	for turn := 0; turn < a.MaxTurns; turn++ {
		out, err := a.request(ctx, turn == 0, web)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				if out.text == "" {
					out.text = "(interrupted by user)"
				}
				a.Messages = append(a.Messages, message("assistant", out.text))
			} else if turn == 0 {
				a.Messages = a.Messages[:len(a.Messages)-1]
			}
			return "", err
		}
		reply := message("assistant", out.text)
		a.Messages = append(a.Messages, reply)
		if len(out.calls) == 0 {
			if p.deferred && proseEdit.MatchString(out.text) {
				if reminded {
					return a.stop("stalled", "편집 도구를 호출하지 않아 변경을 완료하지 못했습니다.")
				}
				reminded = true
				a.Messages = append(a.Messages, message("user", "[Ollacode] No edit was executed. If still requested, use the native tool call now. Do not output JSON as text. Do not guess missing content."))
				continue
			}
			a.Stats.Turns++
			return "", nil
		}
		last, err := a.batch(ctx, p, reply, out.calls, turn)
		if err != nil {
			return "", err
		}
		if p.failed >= 6 {
			return a.stop("stalled", "6라운드 동안 진전이 없습니다. /logs 에서 경로와 인수를 확인하세요.")
		}
		if p.stalled >= 3 {
			return a.stop("stalled", fmt.Sprintf("도구 호출 오류 또는 동일한 조회 결과가 3라운드 연속 반복되어 요청을 중단했습니다 (%d/%d라운드). 마지막 도구: %s.", turn+1, a.MaxTurns, last))
		}
	}
	return a.stop("limit", fmt.Sprintf("요청당 모델 응답 한도(%d라운드)에 도달해 작업을 멈췄습니다. 대화형 모드에서는 “계속”을 입력해 이어갈 수 있습니다.", a.MaxTurns))
}
