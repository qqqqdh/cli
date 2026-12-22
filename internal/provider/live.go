package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

// ErrEnded means the program stopped or was closed. A turn that fails with it before
// any output may be tried once more.
var ErrEnded = errors.New("세션 종료")

// Live keeps one program open for several questions. Its methods may be called from
// any goroutine, but only one Ask runs at a time.
type Live struct {
	client                  *Client
	provider, model, effort string

	mu   sync.Mutex
	conn *conn
	turn *turn
}

type conn struct {
	process Process
	writes  chan []byte
	gone    chan struct{} // closed after the process ended
	thread  *jscompat.Value
	seq     int
}

type turn struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	events chan *jscompat.Value
	print  func(string)
	text   string          // question
	out    strings.Builder // answer so far
	usage  *jscompat.Value
}

// Live prepares a session. The program starts with the first question.
func (c *Client) Live(provider, model, effort string) (*Live, error) {
	if binaries[provider] == "" {
		return nil, errors.New("/live claude|codex|antigravity 요청")
	}
	return &Live{client: c, provider: provider, model: model, effort: effort}, nil
}

// Alive reports whether the program still knows the earlier questions.
func (l *Live) Alive() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.conn != nil
}

// Close stops the program and a running Ask.
func (l *Live) Close() {
	l.mu.Lock()
	c := l.conn
	l.conn = nil
	if l.turn != nil {
		l.turn.cancel(ErrEnded)
	}
	l.mu.Unlock()
	if c == nil {
		return
	}
	c.process.Stop()
	select {
	case <-c.gone:
	case <-time.After(2 * time.Second): // do not hold up the caller for a stuck program
	}
}

// Ask sends a question and passes the answer to print as it arrives. After an error the
// program is closed, and the next question starts a new one without the earlier context.
func (l *Live) Ask(ctx context.Context, question string, print func(string)) (Result, error) {
	if err := l.client.permit(l.provider, Model); err != nil {
		return Result{}, err
	}
	ctx, stop := context.WithTimeoutCause(ctx, defaultTimeout, errTimeout)
	defer stop()
	if err := context.Cause(ctx); err != nil {
		return Result{}, err
	}
	t := &turn{text: session.Mask(question), print: print, events: make(chan *jscompat.Value)}
	t.ctx, t.cancel = context.WithCancelCause(ctx)
	defer t.cancel(nil)
	l.mu.Lock()
	if l.turn != nil {
		l.mu.Unlock()
		return Result{}, errors.New("이미 응답 중")
	}
	l.turn = t
	c := l.conn
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.turn = nil
		l.mu.Unlock()
	}()
	release, err := config.MeterFrom(ctx).Reserve(t.text)
	if err == nil {
		defer release()
		err = l.answer(t, c)
	}
	if err != nil {
		l.Close()
		return Result{}, err
	}
	release()
	config.MeterFrom(ctx).Add(call(l.provider, l.model, t.usage))
	if t.usage == nil {
		t.usage = object()
	}
	return Result{t.out.String(), t.usage}, nil
}

func (l *Live) answer(t *turn, c *conn) error {
	fresh := c == nil
	if fresh {
		var err error
		if c, err = l.open(t); err != nil {
			return err
		}
	}
	defer context.AfterFunc(t.ctx, c.process.Stop)()
	if fresh && l.provider == "codex" {
		c.send(t, object("id", 1, "method", "initialize", "params", object("clientInfo", object("name", "ollacode", "version", "2"))))
	} else {
		l.dispatch(t, c)
	}
	for {
		select {
		case e := <-t.events:
			if done, err := l.event(t, c, e); done || err != nil {
				return err
			}
		case <-t.ctx.Done():
			return context.Cause(t.ctx)
		}
	}
}

func (l *Live) open(t *turn) (*conn, error) {
	command, err := l.client.launcher(t.ctx, l.provider, Model, "")
	if err != nil {
		return nil, err
	}
	dir, err := l.client.workspace(l.provider)
	if err != nil {
		return nil, err
	}
	args, _, err := Invocation(l.provider, Model, l.model, l.effort, "", defaultTimeout)
	if err != nil {
		return nil, err
	}
	switch l.provider {
	case "claude":
		args[slices.Index(args, "--output-format")+1] = "stream-json"
		args = append(args, "--verbose", "--include-partial-messages", "--input-format", "stream-json")
	case "codex":
		flags, err := l.client.readOnly(t.ctx, command, dir)
		if err != nil {
			return nil, err
		}
		args = append([]string{"app-server", "--disable", "shell_tool", "--disable", "unified_exec", "-c", `web_search="disabled"`}, flags...)
	}
	if err := context.Cause(t.ctx); err != nil {
		return nil, err
	}
	diagnostic := &tail{}
	p, err := l.client.Start(Command{Path: command[0], Args: append(command[1:len(command):len(command)], args...), Dir: dir,
		Env: []string{"OLLACODE_DUO_CHILD=1"}, Stderr: diagnostic})
	if err != nil {
		return nil, err
	}
	c := &conn{process: p, writes: make(chan []byte, 8), gone: make(chan struct{})}
	l.mu.Lock()
	l.conn = c
	l.mu.Unlock()
	if t.ctx.Err() != nil { // closed while the program was starting
		p.Stop()
	}
	go c.write()
	go l.read(c, diagnostic)
	return c, nil
}

func (c *conn) write() {
	for {
		select {
		case line := <-c.writes:
			if _, err := c.process.Write(line); err != nil {
				c.process.Stop() // the reader reports the end
				return
			}
		case <-c.gone:
			return
		}
	}
}

func (c *conn) send(t *turn, v *jscompat.Value) {
	select {
	case c.writes <- append(slices.Clone(v.Bytes()), '\n'):
	case <-t.ctx.Done():
	}
}

// read hands every event to the running turn and drops those between two turns.
func (l *Live) read(c *conn, diagnostic *tail) {
	defer close(c.gone)
	var failure error
	lines := scan(c.process.Stdout())
	for failure == nil && lines.Scan() {
		if jscompat.Trim(lines.Text()) == "" {
			continue
		}
		e, err := jscompat.Parse(lines.Bytes())
		if err != nil {
			failure = fmt.Errorf("%s CLI의 출력을 해석할 수 없습니다. %w", l.provider, err)
			break
		}
		l.mu.Lock()
		t := l.turn
		l.mu.Unlock()
		if t != nil {
			select {
			case t.events <- e:
			case <-t.ctx.Done():
			}
		}
	}
	if failure == nil {
		failure = lines.Err()
	}
	if failure != nil {
		c.process.Stop()
	}
	_, _ = c.process.Wait()
	if failure == nil {
		failure = fmt.Errorf("%w · %s", ErrEnded, jscompat.StripVT(session.Mask(diagnostic.last(500))))
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn == c {
		l.conn = nil
		if l.turn != nil {
			l.turn.cancel(failure)
		}
	}
}

func (l *Live) dispatch(t *turn, c *conn) {
	switch l.provider {
	case "claude":
		c.send(t, object("type", "user", "message", object("role", "user", "content", t.text)))
	case "antigravity":
		c.send(t, object("event", "user", "message", object("content", t.text)))
	default:
		c.seq++
		params := object("threadId", c.thread)
		if l.effort != "" {
			_ = params.Set("effort", l.effort)
		}
		_ = params.Set("input", list([]*jscompat.Value{object("type", "text", "text", t.text)}))
		c.send(t, object("id", c.seq, "method", "turn/start", "params", params))
	}
}

func (t *turn) emit(text string) {
	if text != "" {
		t.out.WriteString(text)
		t.print(jscompat.StripVT(text))
	}
}

// snapshot adds the part of a full text that did not arrive in pieces.
func (t *turn) snapshot(v *jscompat.Value) {
	if rest, ok := strings.CutPrefix(v.Text(), t.out.String()); ok {
		t.emit(rest)
	}
}

func (t *turn) finish(text, usage *jscompat.Value) (bool, error) {
	t.snapshot(text)
	if jscompat.Trim(t.out.String()) == "" {
		return true, errors.New("빈 응답")
	}
	t.usage = count(usage)
	return true, nil
}

func (l *Live) event(t *turn, c *conn, e *jscompat.Value) (done bool, err error) {
	switch l.provider {
	case "codex":
		return l.codex(t, c, e)
	case "claude":
		if delta := e.Get("event").Get("delta"); e.Get("type").Text() == "stream_event" && delta.Get("type").Text() == "text_delta" {
			t.emit(delta.Get("text").Text())
		}
		if e.Get("type").Text() == "result" {
			if e.Get("is_error").Truthy() {
				return true, errors.New(firstText(e.Get("result"), e.Get("subtype")))
			}
			return t.finish(e.Get("result"), e.Get("usage"))
		}
	default:
		step := jscompat.LowerASCII(e.Get("step_update").Get("step_type").Text())
		if !strings.Contains(step, "think") && !strings.Contains(step, "reason") && !strings.Contains(step, "tool") {
			t.emit(e.Get("step_update").Get("text_delta").Text())
		}
		if e.Get("event").Text() == "result" {
			r := e.Get("result")
			if r.Get("status").Text() != "SUCCESS" {
				return true, errors.New(firstText(r.Get("error"), r.Get("status")))
			}
			return t.finish(r.Get("response"), r.Get("usage"))
		}
	}
	return false, nil
}

func (l *Live) codex(t *turn, c *conn, e *jscompat.Value) (done bool, err error) {
	if e.Get("error").Truthy() {
		return true, errors.New(firstText(e.Get("error").Get("message")))
	}
	id, params := e.Get("id"), e.Get("params")
	if e.Get("method").Truthy() && id.Kind() != jscompat.Null { // a request to run something
		c.send(t, object("id", id, "error", object("code", -32601, "message", "No tools")))
		return false, nil
	}
	if n, ok := id.Num(); ok && n == 1 {
		c.send(t, object("method", "initialized"))
		start := object("ephemeral", true)
		if l.model != "" {
			_ = start.Set("model", l.model)
		}
		_ = start.Set("sandbox", "read-only")
		_ = start.Set("approvalPolicy", "never")
		c.send(t, object("id", 2, "method", "thread/start", "params", start))
		return false, nil
	} else if ok && n == 2 {
		if c.thread = e.Get("result").Get("thread").Get("id"); c.thread.Kind() == jscompat.Null {
			return true, errors.New("codex 대화 번호를 받지 못했습니다.")
		}
		c.seq = 2
		l.dispatch(t, c)
		return false, nil
	}
	switch e.Get("method").Text() {
	case "item/agentMessage/delta":
		t.emit(params.Get("delta").Text())
	case "item/completed":
		if item := params.Get("item"); item.Get("type").Text() == "agentMessage" {
			t.snapshot(item.Get("text"))
		}
	case "thread/tokenUsage/updated":
		t.usage = object()
		for _, k := range [][2]string{{"input_tokens", "inputTokens"}, {"output_tokens", "outputTokens"}, {"cached_input_tokens", "cachedInputTokens"}} {
			if v := params.Get("tokenUsage").Get("last").Get(k[1]); v != nil {
				_ = t.usage.Set(k[0], v)
			}
		}
	case "turn/completed":
		if status := params.Get("turn").Get("status"); status.Text() != "completed" {
			return true, errors.New(firstText(params.Get("turn").Get("error").Get("message"), status))
		}
		return t.finish(nil, t.usage)
	}
	return false, nil
}

var (
	answerStart = regexp.MustCompile("^" + space + "*(?:```(?:[jJ][sS][oO][nN]" + space + "*|" + space + `*))?\{` + space + `*"[aA][nN][sS][wW][eE][rR]"` + space + "*:" + space + `*"`)
	highHalf    = regexp.MustCompile(`^\\u[dD][89abAB]`)
)

const space = "[\\s\\v\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]"

// answerStream prints only the text of a JSON answer, never the arguments of a tool.
func answerStream(print func(string)) func(string) {
	raw, started, done := "", false, false
	return func(part string) {
		if done {
			return
		}
		raw += part
		if !started {
			at := answerStart.FindStringIndex(raw)
			if at == nil {
				done = jscompat.Len(raw) > 256
				return
			}
			raw, started = raw[at[1]:], true
		}
		i, half := 0, -1
		for i < len(raw) {
			if raw[i] == '"' {
				done = true
				break
			}
			if raw[i] != '\\' {
				i, half = i+1, -1
				continue
			}
			size := 2
			if i+1 < len(raw) && raw[i+1] == 'u' {
				size = 6
			}
			if i+size > len(raw) {
				break
			}
			if half = -1; highHalf.MatchString(raw[i:]) {
				half = i
			}
			i += size
		}
		if half >= 0 && !done { // the second half of an emoji has not arrived
			i = half
		}
		if i == 0 {
			return
		}
		text, err := jscompat.Parse([]byte(`"` + raw[:i] + `"`))
		if err != nil {
			done = true
			return
		}
		print(jscompat.StripVT(text.Text()))
		raw = raw[i:]
	}
}

// Talker is what a Session needs from Live.
type Talker interface {
	Ask(ctx context.Context, question string, print func(string)) (Result, error)
	Alive() bool
	Close()
}

// Session sends only the new messages while the conversation continues, and starts over
// when an earlier message or the tools changed. It is for one goroutine.
type Session struct {
	live  Talker
	rows  []string
	tools string
}

// NewSession uses live for one conversation.
func NewSession(live Talker) *Session { return &Session{live: live} }

// Reset closes the program and forgets what it has seen.
func (s *Session) Reset() {
	s.live.Close()
	s.rows, s.tools = nil, ""
}

// Request asks for the next answer.
func (s *Session) Request(ctx context.Context, messages, tools []*jscompat.Value, contract string, print func(string)) (Result, error) {
	rows := make([]string, len(messages))
	for i, m := range messages {
		rows[i] = string(m.Bytes())
	}
	schema := string(list(tools).Bytes())
	known := len(s.rows)
	var body *jscompat.Value
	if s.live.Alive() && s.tools == schema && len(rows) > known && slices.Equal(rows[:known], s.rows) {
		if messages[known].Get("role").Text() == "assistant" { // its own answer
			known++
		}
		body = object("additionalMessages", list(messages[known:]))
	} else {
		s.Reset()
		body = object("messages", list(messages), "tools", list(tools))
	}
	if len(tools) > 0 {
		print = answerStream(print)
	}
	result, err := s.live.Ask(ctx, "Act as the model for Ollacode. Never use native tools. Use the supplied JSON tool contract only. "+contract+"\n"+string(body.Bytes()), print)
	if err != nil {
		s.Reset()
		return result, err
	}
	s.rows, s.tools = rows, schema
	return result, nil
}
