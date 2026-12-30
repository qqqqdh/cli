package provider

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

// Command is a program to start. Env is added to the environment of Ollacode.
type Command struct {
	Path   string
	Args   []string
	Dir    string
	Env    []string
	Stderr io.Writer
}

// Process is a running program. Write goes to its standard input.
type Process interface {
	io.Writer
	CloseInput() error
	Stdout() io.Reader
	// Stop ends the program with everything it started, so that Stdout ends too.
	// It may be called at any time, also more than once.
	Stop()
	// Wait is called once, after Stdout ended or after Stop. All of Stderr has been
	// written when it returns. The error is for a failure other than an exit code.
	Wait() (code int, err error)
}

// Client runs the providers. Home and Start must be set.
type Client struct {
	Home  config.Home
	Start func(Command) (Process, error)

	mu       sync.Mutex
	agyProbe chan struct{}
	verified map[string]string
	catalogs map[string]cached
}

const (
	defaultTimeout = 3 * time.Minute
	maxLine        = 64 << 20
)

var errTimeout = errors.New("외부 CLI 응답 시간이 초과되었습니다.")

// tail keeps the end of the diagnostics.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if extra := len(t.data) - 8<<10; extra > 0 {
		t.data = append(t.data[:0], t.data[extra:]...)
	}
	return len(p), nil
}

// last returns at most n UTF-16 units from the end.
func (t *tail) last(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.ToValidUTF8(string(t.data), "\uFFFD")
	i := len(s)
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		if n -= jscompat.Len(string(r)); n < 0 {
			break
		}
		i -= size
	}
	return s[i:]
}

func scan(r io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(r)
	s.Buffer(nil, maxLine)
	return s
}

// exec runs a program to its end. Input is closed after it was written, or with hold
// once line returns true.
func (c *Client) exec(ctx context.Context, cmd Command, input string, hold bool, line func([]byte) bool) (int, error) {
	if err := context.Cause(ctx); err != nil {
		return 0, err
	}
	p, err := c.Start(cmd)
	if err != nil {
		return 0, err
	}
	defer context.AfterFunc(ctx, p.Stop)()
	finished := make(chan struct{})
	finish := sync.OnceFunc(func() { close(finished) })
	defer finish()
	go func() { // a program may answer before it has read everything
		_, _ = io.WriteString(p, input) // the exit code tells more than a broken pipe
		if hold {
			<-finished
		}
		_ = p.CloseInput()
	}()
	lines := scan(p.Stdout())
	for lines.Scan() {
		if line(lines.Bytes()) {
			finish()
		}
	}
	finish()
	failure := lines.Err()
	if failure != nil {
		p.Stop()
	}
	code, err := p.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return code, cause
	}
	if failure == nil {
		failure = err
	}
	return code, failure
}

// output runs a program and returns what it printed.
func (c *Client) output(ctx context.Context, cmd Command, input string, timeout time.Duration, limit int) (stdout, stderr string, err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimeout)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var out strings.Builder
	diagnostic := &limited{left: limit, full: func() { stop(errors.New("외부 CLI 출력이 너무 큽니다.")) }}
	cmd.Stderr = diagnostic
	code, err := c.exec(ctx, cmd, input, false, func(b []byte) bool {
		if out.Len()+len(b) >= limit {
			diagnostic.full()
			return true
		}
		out.Write(b)
		out.WriteByte('\n')
		return false
	})
	stderr = diagnostic.String()
	if err == nil && code != 0 {
		err = fmt.Errorf("종료 코드 %d · %s", code, jscompat.Cut(strings.TrimSpace(stderr), 500))
	}
	return out.String(), stderr, err
}

type limited struct {
	strings.Builder
	left int
	full func()
}

func (l *limited) Write(p []byte) (int, error) {
	if l.left -= len(p); l.left < 0 {
		l.full()
		return len(p), nil
	}
	return l.Builder.Write(p)
}

// launcher finds the program and checks its options on first use and after an update.
func (c *Client) launcher(ctx context.Context, provider string, access Access, cwd string) ([]string, error) {
	command, err := Executable(provider, access, cwd)
	if err != nil {
		return nil, err
	}
	target := command[0]
	for _, p := range command[1:] {
		if filepath.IsAbs(p) && strings.HasSuffix(p, ".js") {
			target = p
			break
		}
	}
	mode, _ := Isolation()
	key := mode + "|" + target
	if info, err := os.Stat(target); err == nil && filepath.IsAbs(target) {
		key += fmt.Sprint("|", info.Size(), "|", info.ModTime().UnixNano())
	}
	// Concurrent team workers share one cold agy startup. A cancelled
	// waiter must not stop the probe or inherit another caller's deadline.
	for {
		c.mu.Lock()
		if c.verified[provider] == key {
			c.mu.Unlock()
			return command, nil
		}
		if provider != "antigravity" {
			c.mu.Unlock()
			break
		}
		active := c.agyProbe
		if active == nil {
			c.agyProbe = make(chan struct{})
			c.mu.Unlock()
			defer func() {
				c.mu.Lock()
				close(c.agyProbe)
				c.agyProbe = nil
				c.mu.Unlock()
			}()
			break
		}
		c.mu.Unlock()
		select {
		case <-active:
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	if err := os.MkdirAll(c.Home.Dir(), 0o700); err != nil {
		return nil, err
	}
	args := append(command[1:len(command):len(command)], "--help")
	if provider == "codex" {
		args = append(command[1:len(command):len(command)], "exec", "--help")
	}
	timeout := 20 * time.Second
	// Windows cold starts can exceed a minute under load. Keep the
	// caller's earlier deadline and never retry a model request.
	if runtime.GOOS == "windows" && provider == "antigravity" {
		timeout = defaultTimeout
	}
	out, diagnostic, err := c.output(ctx, Command{Path: command[0], Args: args, Dir: c.Home.Dir()}, "", timeout, 1<<20)
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, fmt.Errorf("%s CLI 확인 실패 · %w", provider, err)
	}
	if missing := MissingFlags(provider, out+"\n"+diagnostic); len(missing) > 0 {
		return nil, errors.New(provider + " 필수 옵션 누락 · " + strings.Join(missing, ", ") + " · ollacode doctor --compat")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.verified == nil {
		c.verified = map[string]string{}
	}
	c.verified[provider] = key
	return command, nil
}

// readOnly returns the flags that keep Codex's MCP servers out of a session.
func (c *Client) readOnly(ctx context.Context, command []string, cwd string) ([]string, error) {
	args := append(command[1:len(command):len(command)], append([]string{"mcp", "list", "--json"}, noPlugins...)...)
	out, _, err := c.output(ctx, Command{Path: command[0], Args: args, Dir: cwd}, "", 15*time.Second, 4<<20)
	if cause := context.Cause(ctx); cause != nil {
		return nil, cause
	}
	var flags []string
	if err == nil {
		flags, err = readOnlyFlags(out)
	}
	if err != nil {
		return nil, errors.New("Codex 읽기 전용 설정을 확인할 수 없습니다. codex mcp list --json 실행 상태를 확인하세요.")
	}
	return flags, nil
}

// workspace is an empty folder for programs that must not see the project.
func (c *Client) workspace(provider string) (string, error) {
	dir := filepath.Join(c.Home.Dir(), "provider-workspaces", provider)
	return dir, os.MkdirAll(dir, 0o700)
}

func (c *Client) permit(provider string, access Access) error {
	// Run and every Live message pass here: /private strict stops them all.
	if err := egress.Check("외부 CLI 요청", provider); err != nil {
		return err
	}
	policy, err := c.Home.Policy(provider)
	if err == nil && policy.Denied(string(access)) {
		err = errors.New("사용자 정책으로 차단 · " + provider + " / " + string(access))
	}
	return err
}

// Request is one question. The zero Timeout means three minutes, the empty Access means Model.
type Request struct {
	Prompt, Model, Effort, Dir string
	Access                     Access
	Timeout                    time.Duration
}

// Result is a complete answer with the counts the program reported, or an empty object.
type Result struct {
	Text  string
	Usage *jscompat.Value
}

// Run asks a provider once in a new process.
func (c *Client) Run(ctx context.Context, provider string, r Request) (Result, error) {
	if r.Access == "" {
		r.Access = Model
	}
	if r.Timeout == 0 {
		r.Timeout = defaultTimeout
	}
	none := Result{}
	if err := c.permit(provider, r.Access); err != nil {
		return none, err
	}
	// /lite: the slot covers probes and the request; waiting is not timed.
	free, err := acquire(ctx)
	if err != nil {
		return none, err
	}
	defer free()
	prompt := session.Mask(r.Prompt)
	command, err := c.launcher(ctx, provider, r.Access, r.Dir)
	if err != nil {
		return none, err
	}
	release, err := config.MeterFrom(ctx).Reserve(prompt)
	if err != nil {
		return none, err
	}
	defer release()
	args, input, err := Invocation(provider, r.Access, r.Model, r.Effort, prompt, r.Timeout)
	if err != nil {
		return none, err
	}
	timed, cancel := context.WithTimeoutCause(ctx, r.Timeout, errTimeout)
	defer cancel()
	if provider == "codex" && r.Access == Read {
		flags, err := c.readOnly(timed, command, r.Dir)
		if err != nil {
			return none, err
		}
		args = append([]string{args[0]}, append(flags, args[1:]...)...)
	}
	if r.Access == Model {
		if r.Dir, err = c.workspace(provider); err != nil {
			return none, err
		}
	}
	var state answer
	var diagnostic tail
	code, err := c.exec(timed, Command{Path: command[0], Args: append(command[1:len(command):len(command)], args...), Dir: r.Dir,
		Env: []string{"OLLACODE_DUO_CHILD=1"}, Stderr: &diagnostic}, input, provider == "antigravity", func(line []byte) bool {
		ended, ok := state.collect(provider, line)
		if !ok {
			fmt.Fprintf(&diagnostic, "\n%s", line)
		}
		return ended
	})
	if cause := context.Cause(timed); cause != nil {
		return none, cause
	}
	text := jscompat.Trim(state.text)
	if err != nil || code != 0 || !state.done || text == "" {
		detail := state.problem
		if err != nil {
			detail = err.Error()
		}
		if detail == "" {
			detail = jscompat.Trim(diagnostic.last(1800))
		}
		if detail == "" {
			detail = "최종 응답이 없습니다."
		}
		return none, fmt.Errorf("%s CLI 실행 실패 (%d): %s", provider, code, detail)
	}
	release()
	config.MeterFrom(ctx).Add(call(provider, r.Model, state.usage))
	if state.usage == nil {
		state.usage = object()
	}
	return Result{text, state.usage}, nil
}

// answer collects the output of a single request.
type answer struct {
	done          bool
	text, problem string
	usage         *jscompat.Value
}

func firstText(values ...*jscompat.Value) string {
	for _, v := range values {
		if v.Truthy() {
			return v.Text()
		}
	}
	return "알 수 없는 오류"
}

// collect reads one line. ok is false when it is not an event.
func (a *answer) collect(provider string, line []byte) (ended, ok bool) {
	if jscompat.Trim(string(line)) == "" {
		return false, true
	}
	e, err := jscompat.Parse(line)
	if err != nil || e.Kind() == jscompat.Null {
		return false, false
	}
	kind := e.Get("type").Text()
	switch {
	case provider == "codex" && kind == "item.completed" && e.Get("item").Get("type").Text() == "agent_message":
		a.text = e.Get("item").Get("text").Text()
	case provider == "codex" && kind == "turn.completed":
		a.done, a.usage = true, count(e.Get("usage"))
	case provider == "codex" && kind == "turn.failed":
		a.problem = firstText(e.Get("error").Get("message"), jscompat.NewString("turn.failed"))
	case provider == "antigravity" && e.Get("event").Text() == "result":
		r := e.Get("result")
		if r.Kind() == jscompat.Null {
			return false, false
		}
		a.done, a.problem = r.Get("status").Text() == "SUCCESS", ""
		if !a.done {
			a.problem = firstText(r.Get("error"), r.Get("status"))
		}
		a.text, a.usage = r.Get("response").Text(), count(r.Get("usage"))
		return true, true
	case provider == "claude" && kind == "result":
		a.done, a.problem = !e.Get("is_error").Truthy() && e.Get("subtype").Text() == "success", ""
		if !a.done {
			var list []string
			for _, x := range e.Get("errors").Items() {
				list = append(list, x.Text())
			}
			a.problem = firstText(e.Get("result"), jscompat.NewString(strings.Join(list, "\n")), e.Get("subtype"))
		}
		a.text, a.usage = e.Get("result").Text(), count(e.Get("usage"))
	}
	return false, true
}

func count(u *jscompat.Value) *jscompat.Value {
	if u.Kind() != jscompat.Object {
		return nil
	}
	return u
}

func tokens(u *jscompat.Value, names ...string) *float64 {
	for _, name := range names {
		if n, ok := u.Get(name).Num(); ok {
			return &n
		}
	}
	return nil
}

func total(u *jscompat.Value, names ...string) (sum float64) {
	for _, name := range names {
		if n := tokens(u, name); n != nil {
			sum += *n
		}
	}
	return sum
}

func call(provider, model string, u *jscompat.Value) config.Call {
	in := tokens(u, "input_tokens", "prompt_eval_count")
	if in != nil && provider == "claude" { // Claude counts cached input separately
		*in += total(u, "cache_read_input_tokens", "cache_creation_input_tokens")
	}
	return config.Call{Provider: provider, Model: model, Input: in, Output: tokens(u, "output_tokens", "eval_count"),
		Cached: tokens(u, "cached_input_tokens", "cache_read_input_tokens", "cache_read_tokens")}
}

// ChatRequest is a turn of the conversation. With a Session the program stays open and
// Preview receives the answer as it arrives.
type ChatRequest struct {
	Messages, Tools []*jscompat.Value
	Model, Effort   string
	Session         *Session
	Preview         func(string)
}

var fence = regexp.MustCompile("^`{3}(?:[jJ][sS][oO][nN])?" + space + "*\n((?s:.*?))\n`{3}$")

// Chat returns one chunk in the format of Ollama. A tool call in it is a proposal: the
// caller checks the name, the arguments and the permission before anything runs. The
// content leaves out what Preview already received.
func (c *Client) Chat(ctx context.Context, provider string, r ChatRequest) (*jscompat.Value, error) {
	contract := "Return only the requested answer."
	if len(r.Tools) > 0 {
		contract = `Return exactly one JSON object. To use an Ollacode tool return {"tool":"name","arguments":{...}}. To answer return {"answer":"your Markdown response"}.`
	}
	var result Result
	var err error
	shown := ""
	if r.Session != nil {
		result, err = r.Session.Request(ctx, r.Messages, r.Tools, contract, func(part string) {
			if r.Preview != nil {
				shown += part
				r.Preview(part)
			}
		})
	} else {
		prompt := strings.Join([]string{"Act as the model for Ollacode. The JSON below contains the conversation in role order.",
			"Use only the supplied tools through the response contract. Do not use native tools.",
			contract, string(object("messages", list(r.Messages), "tools", list(r.Tools)).Bytes())}, "\n")
		result, err = c.Run(ctx, provider, Request{Prompt: prompt, Model: r.Model, Effort: r.Effort})
	}
	if err != nil {
		return nil, err
	}
	message := object("content", result.Text)
	if len(r.Tools) > 0 {
		body := result.Text
		if m := fence.FindStringSubmatch(body); m != nil {
			body = m[1]
		}
		if reply, err := jscompat.Parse([]byte(body)); err == nil {
			tool, args, answer := reply.Get("tool"), reply.Get("arguments"), reply.Get("answer")
			switch {
			case tool.Kind() == jscompat.String && args.Kind() == jscompat.Object:
				call := object("function", object("name", tool, "arguments", args))
				message = object("content", "", "tool_calls", list([]*jscompat.Value{call}))
			case answer.Kind() == jscompat.String:
				message = object("content", answer)
			case tool.Truthy():
				return nil, errors.New(provider + " CLI의 도구 호출 인수가 잘못되었습니다.")
			}
		}
	}
	if content := message.Get("content").Text(); shown != "" && strings.HasPrefix(content, shown) {
		_ = message.Set("content", content[len(shown):])
	}
	return object("message", message, "done", true,
		"prompt_eval_count", total(result.Usage, "input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"),
		"eval_count", total(result.Usage, "output_tokens")), nil
}

func list(v []*jscompat.Value) *jscompat.Value { return jscompat.NewArray(v...) }
