package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
)

// The version 2.0.22 asks for. A newer one makes the SDK probe servers with a request
// that older servers do not expect before initialize.
const protocolVersion = "2025-11-25"

// Progress is a report of a running call.
type Progress struct {
	Progress, Total float64
	Message         string
}

// Result is what a call returns to the model.
type Result struct {
	Text    string
	IsError bool
}

type session struct {
	*sdk.ClientSession
	tap     *tap
	process *process // nil for HTTP
	closing context.Context
	stop    context.CancelFunc

	calls sync.WaitGroup
	mu    sync.Mutex
}

var tokens atomic.Int64

func open(ctx context.Context, cfg *jscompat.Value, diagnostic *tail) (*session, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, connectTimeout, errTimeout)
	defer cancel()
	s := &session{tap: &tap{calls: map[string]*request{}, results: map[string]json.RawMessage{}}}
	s.closing, s.stop = context.WithCancel(context.Background())
	transport, err := s.transport(cfg, diagnostic)
	if err != nil {
		return nil, err
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "ollacode", Version: "0.4.0"}, &sdk.ClientOptions{
		Capabilities: &sdk.ClientCapabilities{},
	})
	s.ClientSession, err = client.Connect(ctx, &sdk.LoggingTransport{Transport: transport, Writer: s.tap}, &sdk.ClientSessionOptions{ProtocolVersion: protocolVersion})
	if err != nil {
		if s.process != nil {
			s.process.Close()
		}
		return nil, explain(ctx, err)
	}
	return s, nil
}

func (s *session) transport(cfg *jscompat.Value, diagnostic *tail) (sdk.Transport, error) {
	if address := cfg.Get("url").Text(); address != "" {
		u, err := url.Parse(address)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, errors.New("Invalid URL")
		}
		if err := egress.Check("MCP 원격 연결", u.Host); err != nil {
			return nil, err
		}
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil // 2.0.22 connects directly
		client := &http.Client{Transport: headers{base, cfg.Get("headers"), origin(u)}}
		if cfg.Get("type").Text() == "sse" {
			return &sdk.SSEClientTransport{Endpoint: address, HTTPClient: client}, nil
		}
		return &sdk.StreamableClientTransport{Endpoint: address, HTTPClient: client}, nil
	}
	spec := proc.StreamSpec{Dir: cfg.Get("cwd").Text(), Env: environment(cfg.Get("env")), Stderr: diagnostic}
	for _, a := range cfg.Get("args").Items() {
		spec.Args = append(spec.Args, plain(a))
	}
	command := cfg.Get("command").Text()
	// A local server can still reach the network (npx -y installs packages).
	if err := egress.Check("MCP 서버 실행", filepath.Base(command)); err != nil {
		return nil, err
	}
	spec.Name = find(command, spec.Dir, spec.Env)
	p, err := proc.Start(spec)
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("spawn %s ENOENT", command)
	}
	if err != nil {
		return nil, err
	}
	s.process = &process{Stream: p, in: bufio.NewReaderSize(p.Stdout(), 64<<10), done: make(chan struct{})}
	return &sdk.IOTransport{Reader: s.process, Writer: s.process, MaxLineLength: -1}, nil
}

// inherited is what a server sees of the environment besides its own settings. Secrets
// of the user must be listed in the settings of a server to reach it.
func inherited() []string {
	if runtime.GOOS == "windows" {
		return []string{"APPDATA", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "PATH", "PROCESSOR_ARCHITECTURE", "SYSTEMDRIVE",
			"SYSTEMROOT", "TEMP", "USERNAME", "USERPROFILE", "PROGRAMFILES",
			"LOGONSERVER", "USERDOMAIN", "WINDIR"} // Node adds these three to every program
	}
	return []string{"HOME", "LOGNAME", "PATH", "SHELL", "TERM", "USER"}
}

// plain is String(v): settings may hold numbers and booleans where text is expected.
func plain(v *jscompat.Value) string {
	switch v.Kind() {
	case jscompat.String:
		return v.Text()
	case jscompat.Array:
		var parts []string
		for _, x := range v.Items() {
			if x.Kind() == jscompat.Null {
				parts = append(parts, "")
			} else {
				parts = append(parts, plain(x))
			}
		}
		return strings.Join(parts, ",")
	case jscompat.Object:
		return "[object Object]"
	}
	return string(v.Normalize().Bytes())
}

func environment(own *jscompat.Value) []string {
	env := []string{}
	for _, key := range inherited() {
		if v, ok := os.LookupEnv(key); ok && !strings.HasPrefix(v, "()") { // exported shell functions
			env = append(env, key+"="+v)
		}
	}
	for _, key := range own.Keys() {
		env = append(env, key+"="+plain(own.Get(key)))
	}
	return env
}

// find looks a command up in the PATH the server gets, which its settings may change.
func find(command, dir string, env []string) string {
	if command == "" || strings.ContainsAny(command, `/\`) {
		if dir != "" && command != "" && !filepath.IsAbs(command) {
			return filepath.Join(dir, command)
		}
		return command
	}
	list := ""
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			list = v
		}
	}
	for _, d := range filepath.SplitList(list) {
		if !filepath.IsAbs(d) { // never the current folder
			continue
		}
		if p, err := exec.LookPath(filepath.Join(d, command)); err == nil {
			return p
		}
	}
	return command
}

type headers struct {
	next   http.RoundTripper
	own    *jscompat.Value
	origin string // of the address in the settings
}

func origin(u *url.URL) string {
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	// An SSE server names the address for messages itself. It must not send the user's
	// headers elsewhere. Redirects, which have a Response, are limited by the SDK.
	if to := origin(r.URL); to != h.origin && r.Response == nil {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, fmt.Errorf("Endpoint origin does not match connection origin: %s", to)
	}
	r = r.Clone(r.Context())
	for _, key := range h.own.Keys() {
		r.Header.Set(key, plain(h.own.Get(key)))
	}
	return h.next.RoundTrip(r)
}

// process is a server on stdin and stdout.
type process struct {
	*proc.Stream
	in   *bufio.Reader
	line []byte
	once sync.Once
	done chan struct{}
}

// Read passes on the lines that are JSON objects. Many servers also print greetings and
// logs to stdout, which must not end the connection.
func (p *process) Read(b []byte) (int, error) {
	for len(p.line) == 0 {
		line, err := p.in.ReadBytes('\n')
		if t := bytes.TrimSpace(line); len(t) > 0 && (t[0] == '{' || t[0] == '[') && json.Valid(t) {
			p.line = append(t, '\n')
			break
		}
		if err != nil {
			return 0, err
		}
	}
	n := copy(b, p.line)
	p.line = p.line[n:]
	return n, nil
}

// Close asks the server to leave by ending its input and stops the whole tree if it
// does not within two seconds.
func (p *process) Close() error {
	p.once.Do(func() {
		p.CloseInput()
		go func() {
			io.Copy(io.Discard, p.Stdout())
			p.Wait()
			close(p.done)
		}()
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			p.Stop()
			<-p.done
		}
	})
	<-p.done
	return nil
}

func (s *session) wait() { _ = s.ClientSession.Wait() }

// close ends the calls that still run before the connection: the SDK would wait for them,
// and it cannot tell the server about a cancelled call once it is closing. A server that
// is reached over the network gets two seconds, as a process does.
func (s *session) close() {
	s.mu.Lock()
	s.stop()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.calls.Wait()
		_ = s.ClientSession.Close()
		close(done)
	}()
	if s.process != nil {
		s.process.Close()
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (s *session) list(ctx context.Context) ([]Tool, error) {
	tools := []Tool{}
	for cursor := ""; ; {
		var next string
		raw, err := s.send(ctx, connectTimeout, nil, func(ctx context.Context, meta sdk.Meta) (any, error) {
			r, err := s.ListTools(ctx, &sdk.ListToolsParams{Meta: meta, Cursor: cursor})
			if err == nil {
				next = r.NextCursor
			}
			return r, err
		})
		if err != nil {
			return nil, err
		}
		for _, t := range raw.Get("tools").Items() {
			tools = append(tools, newTool(t))
		}
		if next == "" {
			return tools, nil
		}
		if next == cursor {
			return nil, errors.New("서버가 도구 목록의 같은 쪽을 반복해서 돌려줍니다.")
		}
		cursor = next
	}
}

func newTool(v *jscompat.Value) Tool {
	def := jscompat.NewObject()
	for _, key := range []string{"name", "description", "inputSchema", "annotations"} {
		if x := v.Get(key); x != nil {
			_ = def.Set(key, x)
		}
	}
	return Tool{Name: v.Get("name").Text(), Description: v.Get("description").Text(), Definition: def}
}

func (s *session) call(ctx context.Context, tool string, args *jscompat.Value, timeout time.Duration, progress func(Progress)) (Result, error) {
	if args == nil {
		args = jscompat.NewObject()
	}
	raw, err := s.send(ctx, timeout, progress, func(ctx context.Context, meta sdk.Meta) (any, error) {
		return s.CallTool(ctx, &sdk.CallToolParams{Meta: meta, Name: tool, Arguments: args})
	})
	if err != nil {
		return Result{}, err
	}
	return format(raw), nil
}

var errTimeout = errors.New("MCP error -32001: Request timed out")

// send runs one request and returns the result as the server wrote it. The types of the
// SDK would lose the order of keys, which the model and the user see.
func (s *session) send(ctx context.Context, timeout time.Duration, progress func(Progress), f func(context.Context, sdk.Meta) (any, error)) (*jscompat.Value, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(s.closing, func() { cancel(errClosed) })()
	timer := time.AfterFunc(timeout, func() { cancel(errTimeout) })
	defer timer.Stop()
	token := fmt.Sprint("ollacode-", tokens.Add(1))
	s.mu.Lock()
	if s.closing.Err() != nil {
		s.mu.Unlock()
		return nil, errClosed
	}
	s.calls.Add(1)
	defer s.calls.Done()
	s.mu.Unlock()
	// The tap sees messages in the order they arrive. The SDK handles notifications in the
	// background, where the last ones can come after the answer or the end of the server.
	s.tap.watch(token, func() { timer.Reset(timeout) }, progress)
	typed, err := f(ctx, sdk.Meta{"progressToken": token})
	if err != nil && s.closing.Err() != nil && s.process == nil {
		s.tap.cancelled(token, time.Second)
	}
	if err != nil && ctx.Err() != nil && progress != nil {
		s.drain(token)
	}
	if err != nil {
		err = explain(ctx, err) // before a slow callback lets the deadline pass
	}
	raw := s.tap.take(token)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return jscompat.From(typed)
	}
	return jscompat.Parse(raw)
}

// drainTime is how long a stopped call waits for the last reports of its server.
const drainTime = time.Second

// drain reads what the server reported before it heard that the call was stopped: its
// answer to a ping comes after that. A server that is silent costs the caller drainTime.
func (s *session) drain(token string) {
	ctx, cancel := context.WithTimeout(s.closing, drainTime)
	defer cancel()
	s.tap.cancelled(token, drainTime)
	_ = s.Ping(ctx, nil)
}

func explain(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	var wire *jsonrpc.Error
	switch {
	case errors.As(err, &wire):
		return fmt.Errorf("MCP error %d: %s", wire.Code, wire.Message)
	// A server exiting during initialize can close the writer before the reader sees EOF.
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, syscall.EPIPE), errors.Is(err, sdk.ErrConnectionClosed):
		return errClosed
	}
	return err
}

func format(r *jscompat.Value) Result {
	var parts []string
	for _, c := range r.Get("content").Items() {
		switch kind := c.Get("type").Text(); kind {
		case "text":
			parts = append(parts, c.Get("text").Text())
		case "resource":
			if text := c.Get("resource").Get("text"); text.Kind() != jscompat.Null {
				parts = append(parts, text.Text())
			} else {
				parts = append(parts, "[resource "+c.Get("resource").Get("uri").Text()+"]")
			}
		case "resource_link":
			parts = append(parts, "[resource "+c.Get("uri").Text()+"]")
		default:
			parts = append(parts, "["+kind+" content omitted]")
		}
	}
	if v := r.Get("structuredContent"); len(parts) == 0 && v.Truthy() {
		parts = append(parts, indent(v))
	}
	text := strings.Join(parts, "\n")
	if text == "" {
		text = "(empty result)"
	}
	if r.Get("isError").Truthy() {
		return Result{"ERROR: " + text, true}
	}
	return Result{Text: text}
}

// indent is JSON.stringify(v, null, 1).
func indent(v *jscompat.Value) string {
	var b bytes.Buffer
	if json.Indent(&b, v.Bytes(), "", " ") != nil {
		return string(v.Bytes())
	}
	return b.String()
}

// tap reads the log of the SDK's LoggingTransport, one "read: " or "write: " line per
// message, to keep the original text of the results that are waited for.
type tap struct {
	mu      sync.Mutex
	calls   map[string]*request // by progress token
	results map[string]json.RawMessage
}

type request struct {
	alive     func()         // called with the lock held for every report
	progress  func(Progress) // may be nil, may use the session
	reports   []Progress     // not yet passed to progress
	busy      bool           // deliver runs
	delivery  sync.WaitGroup
	id        string
	cancelled chan struct{} // closed when the server has been told
	once      sync.Once
}

func (t *tap) watch(token string, alive func(), progress func(Progress)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls[token] = &request{alive: alive, progress: progress, cancelled: make(chan struct{})}
}

// deliver passes on the reports of one call in order. It holds no lock meanwhile and is
// not the reader of the SDK, because the callback may wait for another call to the server.
func (t *tap) deliver(c *request) {
	for {
		t.mu.Lock()
		if len(c.reports) == 0 {
			c.busy = false
			t.mu.Unlock()
			return
		}
		p := c.reports[0]
		c.reports = c.reports[1:]
		t.mu.Unlock()
		c.progress(p)
	}
}

// cancelled waits until the server has been told that the call is cancelled. The SDK
// does that in the background and gives up when the connection starts to close.
func (t *tap) cancelled(token string, limit time.Duration) {
	t.mu.Lock()
	c := t.calls[token].cancelled
	t.mu.Unlock()
	select {
	case <-c:
	case <-time.After(limit):
	}
}

// take ends the watch and returns the result, if any. Every report that has arrived has
// been passed on when it returns, and none is passed on later.
func (t *tap) take(token string) json.RawMessage {
	c, raw := t.remove(token)
	c.delivery.Wait()
	return raw
}

func (t *tap) remove(token string) (*request, json.RawMessage) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.calls[token]
	id := c.id
	raw := t.results[id]
	delete(t.results, id)
	delete(t.calls, token)
	if len(t.calls) == 0 {
		clear(t.results)
	}
	return c, raw
}

func (t *tap) Write(line []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.calls) == 0 {
		return len(line), nil
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Result json.RawMessage `json:"result"`
		Params struct {
			Token any `json:"progressToken"`
			Progress
			RequestID json.RawMessage `json:"requestId"`
			Meta      struct {
				Token any `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if text, ok := bytes.CutPrefix(line, []byte("write: ")); ok {
		if json.Unmarshal(text, &m) == nil {
			if token, ok := m.Params.Meta.Token.(string); ok && len(m.ID) > 0 {
				if c := t.calls[token]; c != nil {
					c.id = string(m.ID)
				}
			}
			for _, c := range t.calls {
				// Over HTTP a request is logged only when the server starts to answer.
				if m.Method == "notifications/cancelled" && (c.id == "" || c.id == string(m.Params.RequestID)) {
					c.once.Do(func() { close(c.cancelled) })
				}
			}
		}
	} else if text, ok := bytes.CutPrefix(line, []byte("read: ")); ok {
		if json.Unmarshal(text, &m) != nil {
			return len(line), nil
		}
		if len(m.Result) > 0 { // the answer may be logged before the request
			t.results[string(m.ID)] = m.Result
		} else if m.Method == "notifications/progress" {
			if c := t.calls[fmt.Sprint(m.Params.Token)]; c != nil {
				c.alive()
				if c.progress != nil {
					c.reports = append(c.reports, m.Params.Progress)
					if !c.busy {
						c.busy = true
						c.delivery.Go(func() { t.deliver(c) })
					}
				}
			}
		}
	}
	return len(line), nil
}

// tail keeps the end of what a server printed to stderr.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if n := len(t.buf) - 8000; n > 0 {
		t.buf = append(t.buf[:0], t.buf[n:]...)
	}
	return len(p), nil
}

func (t *tail) last(n int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.buf[max(0, len(t.buf)-n):]
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
}
