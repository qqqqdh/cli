// Package mcp runs the MCP servers of the user. Servers start lazily: when one of
// their tools is called, when a message mentions them, or when they are marked
// essential. Tool lists are cached on disk so tools can be found without starting them.
package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type Status string

const (
	Idle       Status = "idle"
	Connecting Status = "connecting"
	Connected  Status = "connected"
	Failed     Status = "failed"
	Disabled   Status = "disabled"
)

const (
	connectTimeout = 180 * time.Second // the first npx run downloads the package
	callTimeout    = 600 * time.Second
)

// Tool is one tool of a server as the server described it.
type Tool struct {
	Name, Description string
	Definition        *jscompat.Value // name, description, inputSchema and annotations
}

// Server is a snapshot of one registered server.
type Server struct {
	Name   string
	Config *jscompat.Value
	Tools  []Tool
	Cached bool // the tool list is known
	Status Status
	Error  string
}

// Found is a tool together with the server that has it.
type Found struct {
	Server string
	Tool   Tool
}

type Options struct {
	CacheDir       string        // empty keeps no tool lists
	DirectLimit    int           // the largest server whose tools the model sees directly; 0 means 20
	MaxDirect      int           // direct tools of all servers together; 0 means 30
	Idle           time.Duration // stops a quiet server; 0 never does
	DuoTimeout     time.Duration // for calls of the built-in duo server; 0 means 26 minutes
	CatalogVersion string        // makes cached tool lists of the built-in duo server stale
	Dir            string        // where servers run that do not set cwd; empty means the folder of this process
	// OnStatus is called after every change of a status that Register, Disconnect and
	// Close did not make. It is called without a lock, from any goroutine.
	OnStatus func(*Manager, Server)
}

type entry struct {
	Server
	stderr  tail
	session *session
	attempt *attempt // the latest one to connect
	timer   *time.Timer
	active  int
}

type attempt struct {
	done chan struct{}
	err  error // set before done is closed
}

type Manager struct {
	opt      Options
	ctx      context.Context
	cancel   context.CancelFunc
	starting sync.WaitGroup

	mu      sync.Mutex
	order   []string
	servers map[string]*entry
	modes   map[string]string
}

func New(opt Options) *Manager {
	if opt.DirectLimit == 0 {
		opt.DirectLimit = 20
	}
	if opt.MaxDirect == 0 {
		opt.MaxDirect = 30
	}
	if opt.DuoTimeout == 0 {
		opt.DuoTimeout = 26 * time.Minute
	}
	m := &Manager{opt: opt, servers: map[string]*entry{}, modes: map[string]string{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	return m
}

// RegisterAll registers servers without starting them and waits for the essential ones.
func (m *Manager) RegisterAll(ctx context.Context, servers *jscompat.Value) {
	var wg sync.WaitGroup
	for _, name := range servers.Keys() {
		cfg := servers.Get(name)
		m.Register(name, cfg)
		if cfg.Get("essential").Truthy() && !cfg.Get("disabled").Truthy() {
			wg.Go(func() { _ = m.Ensure(ctx, name) })
		}
	}
	wg.Wait()
}

func (m *Manager) Register(name string, cfg *jscompat.Value) {
	e := &entry{Server: Server{Name: name, Config: cfg, Status: Idle}}
	if cfg.Get("disabled").Truthy() {
		e.Status = Disabled
	} else {
		e.Tools, e.Cached = m.readCatalog(name, cfg)
	}
	m.mu.Lock()
	old := m.servers[name]
	if old == nil {
		m.order = append(m.order, name)
	}
	m.servers[name] = e
	s := old.release()
	m.computeModes()
	m.mu.Unlock()
	if s != nil {
		go s.close()
	}
}

// release takes the session out of the entry. The caller holds the lock.
func (e *entry) release() *session {
	if e == nil {
		return nil
	}
	if e.timer != nil {
		e.timer.Stop()
	}
	s := e.session
	e.session = nil
	return s
}

// Connect registers a server and starts it now. The result is in its status.
func (m *Manager) Connect(ctx context.Context, name string, cfg *jscompat.Value) Server {
	m.Register(name, cfg)
	_ = m.Ensure(ctx, name)
	s, _ := m.Server(name)
	if s.Status == Disabled {
		m.report(s)
	}
	return s
}

func (m *Manager) report(s Server) {
	if m.opt.OnStatus != nil {
		m.opt.OnStatus(m, s)
	}
}

// Ensure starts the server if needed and returns once it is connected. Starting goes
// on for other callers when ctx ends.
func (m *Manager) Ensure(ctx context.Context, name string) error { return m.ensure(ctx, name, nil) }

func (m *Manager) ensure(ctx context.Context, name string, only *jscompat.Value) error {
	m.mu.Lock()
	e := m.servers[name]
	switch {
	case only != nil && (e == nil || e.Config != only):
		m.mu.Unlock()
		return ErrReplaced
	case e == nil:
		m.mu.Unlock()
		return fmt.Errorf("MCP 서버 '%s'가 설정되어 있지 않습니다.", name)
	case e.Status == Disabled:
		m.mu.Unlock()
		return fmt.Errorf("MCP 서버 '%s'는 비활성화되어 있습니다.", name)
	case m.ctx.Err() != nil:
		m.mu.Unlock()
		return errClosed
	case e.Status == Connected:
		m.touch(e)
		m.mu.Unlock()
		return nil
	case e.Status != Connecting:
		e.Status, e.Error = Connecting, ""
		a := &attempt{done: make(chan struct{})}
		e.attempt = a
		m.starting.Add(1)
		go m.start(e, a, e.Server)
	}
	a := e.attempt
	m.mu.Unlock()
	select {
	case <-a.done:
		return a.err
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// Prefetch connects in the background, such as when a message mentions the server.
func (m *Manager) Prefetch(name string) { go m.Ensure(m.ctx, name) }

func (m *Manager) start(e *entry, a *attempt, connecting Server) {
	m.report(connecting)
	s, err := open(m.ctx, e.Config, m.opt.Dir, &e.stderr)
	var tools []Tool
	if err == nil {
		tools, err = s.list(m.ctx)
	}
	m.mu.Lock()
	replaced := m.servers[e.Name] != e
	switch {
	case replaced:
		a.err = fmt.Errorf("MCP 서버 '%s'의 설정이 연결 중에 바뀌었습니다.", e.Name)
	case m.ctx.Err() != nil: // Close may have looked for sessions already
		e.Status, a.err = Idle, errClosed
	case err != nil:
		e.Status, e.Error = Failed, err.Error()
		if d := e.stderr.last(1500); d != "" {
			e.Error += "\n" + d
		}
		a.err = fmt.Errorf("MCP 서버 '%s' 연결 실패: %w", e.Name, err)
	default:
		e.session, e.Tools, e.Cached, e.Status = s, tools, true, Connected
		m.touch(e)
	}
	m.computeModes()
	snapshot := e.Server
	close(a.done)
	m.mu.Unlock()
	if a.err != nil {
		if s != nil {
			s.close()
		}
	} else {
		m.writeCatalog(e.Name, e.Config, tools)
		go m.watch(e, s)
	}
	m.starting.Done() // before the callback, which may close the manager
	if !replaced {
		m.report(snapshot)
	}
}

// watch notices a server that ended by itself, so that the next call starts it again.
// 2.0.22 kept such a server as connected and every later call failed.
func (m *Manager) watch(e *entry, s *session) {
	s.wait()
	m.mu.Lock()
	gone := e.session == s
	if gone {
		e.release()
		e.Status = Idle
		m.computeModes()
	}
	snapshot := e.Server
	m.mu.Unlock()
	if gone {
		m.report(snapshot)
		s.close()
	}
}

// touch restarts the idle timer. The caller holds the lock.
func (m *Manager) touch(e *entry) {
	if e.active > 0 || m.opt.Idle <= 0 || e.Config.Get("essential").Truthy() {
		return
	}
	if e.timer != nil {
		e.timer.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(m.opt.Idle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if e.timer == t && e.active == 0 && e.Status == Connected {
			m.stop(e)
		}
	})
	e.timer = t
}

// stop ends the session in the background. The caller holds the lock.
func (m *Manager) stop(e *entry) <-chan struct{} {
	done := make(chan struct{})
	s := e.release()
	e.Status = Idle
	m.computeModes()
	snapshot := e.Server
	go func() {
		m.report(snapshot)
		s.close()
		close(done)
	}()
	return done
}

// Stop ends a running server but keeps it and its tool list.
func (m *Manager) Stop(name string) {
	m.mu.Lock()
	e := m.servers[name]
	if e == nil || e.Status != Connected {
		m.mu.Unlock()
		return
	}
	done := m.stop(e)
	m.mu.Unlock()
	<-done
}

// Disconnect ends a server and forgets it.
func (m *Manager) Disconnect(name string) {
	m.mu.Lock()
	s := m.servers[name].release()
	delete(m.servers, name)
	m.order = slices.DeleteFunc(m.order, func(n string) bool { return n == name })
	m.computeModes()
	m.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// Close ends every server, also those that are still starting.
func (m *Manager) Close() {
	m.cancel()
	var wg sync.WaitGroup
	m.mu.Lock()
	for _, e := range m.servers {
		if s := e.release(); s != nil {
			e.Status = Idle
			wg.Go(s.close)
		}
	}
	m.mu.Unlock()
	wg.Wait()
	m.starting.Wait()
}

// Call runs a tool. progress may be nil. The deadline moves with every progress report.
func (m *Manager) Call(ctx context.Context, server, tool string, args *jscompat.Value, progress func(Progress)) (Result, error) {
	return m.CallOnly(ctx, server, nil, tool, args, progress)
}

// ErrReplaced means that the server a call was meant for is registered differently now.
var ErrReplaced = errors.New("MCP 서버 설정이 바뀌었습니다")

// CallOnly is Call for the registration that has this Config, compared by identity. If
// the server was registered again or removed, it returns ErrReplaced and calls nothing.
func (m *Manager) CallOnly(ctx context.Context, server string, only *jscompat.Value, tool string, args *jscompat.Value, progress func(Progress)) (Result, error) {
	if err := m.ensure(ctx, server, only); err != nil {
		return Result{}, err
	}
	m.mu.Lock()
	e := m.servers[server]
	if only != nil && (e == nil || e.Config != only) {
		m.mu.Unlock()
		return Result{}, ErrReplaced
	}
	if e == nil || e.session == nil {
		m.mu.Unlock()
		return Result{}, fmt.Errorf("MCP 서버 '%s'의 연결이 끊겼습니다.", server)
	}
	s := e.session
	e.active++
	if e.timer != nil {
		e.timer.Stop()
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		e.active--
		if e.Status == Connected {
			m.touch(e)
		}
	}()
	timeout := callTimeout
	if e.Config.Get("builtin").Text() == "duo" {
		timeout = m.opt.DuoTimeout
	}
	return s.call(ctx, tool, args, timeout, progress)
}

func (m *Manager) filter(keep func(*entry) bool) (out []Server) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range m.order {
		if e := m.servers[name]; keep(e) {
			out = append(out, e.Server)
		}
	}
	return
}

func (m *Manager) Servers() []Server { return m.filter(func(*entry) bool { return true }) }

// Dir is the folder where servers run that do not set cwd.
func (m *Manager) Dir() string { return m.opt.Dir }

func (m *Manager) Server(name string) (Server, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.servers[name]; e != nil {
		return e.Server, true
	}
	return Server{}, false
}

func names(list []Server) (out []string) {
	for _, s := range list {
		out = append(out, s.Name)
	}
	return
}

// Enabled lists the servers that may be started.
func (m *Manager) Enabled() []Server {
	return m.filter(func(e *entry) bool { return e.Status != Disabled })
}

// Known lists the servers whose tools are known, running or from an earlier run.
func (m *Manager) Known() []Server {
	return m.filter(func(e *entry) bool { return e.Status != Disabled && len(e.Tools) > 0 })
}

// Pending names the servers that are starting.
func (m *Manager) Pending() []string {
	return names(m.filter(func(e *entry) bool { return e.Status == Connecting }))
}

// Uncatalogued names the servers that must be started before their tools can be searched.
func (m *Manager) Uncatalogued() []string {
	return names(m.filter(func(e *entry) bool { return e.Status != Disabled && len(e.Tools) == 0 }))
}

// RelevantTo names the enabled servers whose trigger words appear in the text.
func (m *Manager) RelevantTo(text string) []string {
	return names(m.filter(func(e *entry) bool {
		_, triggers := Meta(e.Name, e.Config)
		return e.Status != Disabled && MatchesTriggers(text, triggers)
	}))
}

// computeModes gives small running servers direct tools while the budget lasts. The
// caller holds the lock.
func (m *Manager) computeModes() {
	clear(m.modes)
	var running []*entry
	for _, name := range m.order {
		if e := m.servers[name]; e.Status == Connected {
			running = append(running, e)
		}
	}
	slices.SortStableFunc(running, func(a, b *entry) int { return len(a.Tools) - len(b.Tools) })
	budget := m.opt.MaxDirect
	for _, e := range running {
		mode, n := "auto", len(e.Tools)
		if v := e.Config.Get("mode"); v.Kind() != jscompat.Null {
			mode = v.Text()
		}
		if mode == "auto" {
			mode = "router"
			if n <= m.opt.DirectLimit && n <= budget {
				mode = "direct"
			}
		}
		if mode == "direct" {
			budget -= n
		}
		m.modes[e.Name] = mode
	}
}

// Mode is direct or router.
func (m *Manager) Mode(name string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if mode, ok := m.modes[name]; ok {
		return mode
	}
	return "router"
}

// Modes lists the modes of the running servers.
func (m *Manager) Modes() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.modes)
}

// DirectTools lists the tools the model sees without the router.
func (m *Manager) DirectTools() (out []Found) {
	for _, s := range m.filter(func(e *entry) bool { return e.Status == Connected }) {
		direct := m.Mode(s.Name) == "direct"
		var pinned []string
		for _, v := range s.Config.Get("pinnedTools").Items() {
			pinned = append(pinned, v.Text())
		}
		for _, t := range s.Tools {
			if direct || slices.Contains(pinned, t.Name) {
				out = append(out, Found{s.Name, t})
			}
		}
	}
	return
}

// Resolve accepts "tool", "server/tool" and "mcp__server__tool".
func (m *Manager) Resolve(ref string) (Found, bool) {
	server, tool := "", jscompat.Trim(ref)
	if rest, ok := strings.CutPrefix(tool, "mcp__"); ok && len(rest) > 0 {
		if i := strings.Index(rest[1:], "__"); i >= 0 && len(rest) > i+3 {
			server, tool = rest[:i+1], rest[i+3:]
		}
	}
	if server == "" {
		if i := strings.IndexByte(tool, '/'); i > 0 && i < len(tool)-1 {
			server, tool = tool[:i], tool[i+1:]
		}
	}
	for _, s := range m.Known() {
		if server != "" && s.Name != server {
			continue
		}
		for _, t := range s.Tools {
			if t.Name == tool {
				return Found{s.Name, t}, true
			}
		}
	}
	return Found{}, false
}

// Search ranks the known tools. An empty server searches all of them.
func (m *Manager) Search(query, server string, limit int) []Found {
	terms := strings.FieldsFunc(jscompat.Lower(query), func(r rune) bool { return jscompat.IsSpace(r) || strings.ContainsRune(",_-/", r) })
	type scored struct {
		Found
		score int
	}
	var hits []scored
	for _, s := range m.Known() {
		if server != "" && s.Name != server {
			continue
		}
		base := 0
		if len(terms) > 0 && jscompat.Lower(s.Name) == terms[0] {
			base = 1
		}
		for _, t := range s.Tools {
			name, about, score := jscompat.Lower(t.Name), jscompat.Lower(t.Description), base
			for _, term := range terms {
				if name == term {
					score += 10
				} else if strings.Contains(name, term) {
					score += 4
				}
				if strings.Contains(about, term) {
					score += 2
				}
			}
			if score > 1 {
				hits = append(hits, scored{Found{s.Name, t}, score})
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return b.score - a.score })
	// Like JS slice(0, limit): a negative limit counts back from the end.
	end := min(limit, len(hits))
	if limit < 0 {
		end = max(0, len(hits)+limit)
	}
	var out []Found
	for _, h := range hits[:end] {
		out = append(out, h.Found)
	}
	return out
}

var errClosed = errors.New("MCP error -32000: Connection closed")
