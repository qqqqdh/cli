// Package core serves the newline-delimited JSON-RPC 2.0 bridge used while the
// JavaScript UI and the Go tools live side by side. See contract/README.md.
package core

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/tools"
)

const (
	ProtocolVersion = 1
	maxMessage      = 32 << 20
	maxPlans        = 256

	codeParse     = -32700
	codeRequest   = -32600
	codeMethod    = -32601
	codeParams    = -32602
	codeTool      = -32000
	codeVersion   = -32001
	codeNotReady  = -32002
	codePlan      = -32003
	codeCancelled = -32004
	codeDenied    = -32005
)

type rpcError struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

var errNotReady = &rpcError{Code: codeNotReady, Message: "initialize가 먼저 필요합니다"}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type Options struct {
	Version    string
	TestTools  bool          // adds approval_probe, which never touches files
	PlanTTL    time.Duration // how long an unused plan stays valid; 0 means five minutes
	ConfirmTTL time.Duration // how long an open question waits; 0 means PlanTTL if set, else 12 hours
	Home       config.Home   // empty means the home directory of the user
}

type plan struct {
	id, session, run string
	ask              bool
	key              string // what "always allow" remembers; empty when nothing may be remembered
	label, preview   string
	edits            bool
	writes           bool         // the core itself changes a file
	mcp              bool         // the result tells whether the tool failed
	duoEdits         atomic.Bool  // the built-in duo server has started to edit files
	recheck          func() error // rules that may have changed since the plan was made
	do               func(context.Context) (tools.Output, error)
	expires          time.Time
}

type probeArgs struct {
	Label   string `json:"label"`
	DelayMS int    `json:"delay_ms"`
}

type run struct {
	session string
	asking  bool // waits for an answer; guarded by Server.mu
	cancel  context.CancelFunc
	seq     int
}

type Server struct {
	opt Options
	ctx context.Context

	writeMu sync.Mutex
	out     io.Writer

	statusMu sync.Mutex // keeps mcp.status messages in order; taken before mu

	mu      sync.Mutex
	ready   bool
	plans   map[string]*plan
	runs    map[string]*run
	replies map[string]chan message
	always  map[string]map[string]bool // approvals by session
	nextID  int
	probes  int
	mcp     *mcp.Manager // nil until servers are registered
}

// Serve handles messages until in ends, then cancels whatever is still running.
func Serve(ctx context.Context, in io.Reader, out io.Writer, opt Options) error {
	if opt.ConfirmTTL == 0 {
		opt.ConfirmTTL = opt.PlanTTL
	}
	if opt.ConfirmTTL == 0 {
		opt.ConfirmTTL = 12 * time.Hour
	}
	if opt.Home == "" {
		home, err := config.UserHome()
		if err != nil {
			return err
		}
		opt.Home = home
	}
	if opt.PlanTTL == 0 {
		opt.PlanTTL = 5 * time.Minute
	}
	ctx, stop := context.WithCancel(ctx)
	s := &Server{opt: opt, ctx: ctx, out: out, plans: map[string]*plan{}, runs: map[string]*run{}, replies: map[string]chan message{}, always: map[string]map[string]bool{}}
	var wg sync.WaitGroup
	defer wg.Wait()
	defer s.closeMCP()
	defer stop()
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 64<<10), maxMessage)
	for scan.Scan() {
		var m message
		if err := json.Unmarshal(scan.Bytes(), &m); err != nil {
			s.reply(json.RawMessage("null"), nil, &rpcError{Code: codeParse, Message: "JSON 형식 오류"})
			continue
		}
		if m.JSONRPC != "2.0" {
			s.reply(m.ID, nil, &rpcError{Code: codeRequest, Message: "jsonrpc 2.0 메시지가 아닙니다"})
			continue
		}
		if m.Method == "" {
			s.answer(m)
			continue
		}
		if m.ID == nil {
			continue // no client notifications are defined
		}
		// Ordering matters for these: a cancel or run must see the plan sent before it.
		var start func() (any, error)
		var err error
		switch m.Method {
		case "tool.run":
			start, err = s.begin(m.Params)
		case "mcp.connect", "mcp.stop", "mcp.disconnect", "mcp.close":
			start, err = s.beginMCP(m.Method, m.Params)
		default:
			res, err := s.handle(m)
			s.reply(m.ID, res, err)
			continue
		}
		if err != nil {
			s.reply(m.ID, nil, err)
			continue
		}
		wg.Go(func() {
			res, err := start()
			s.reply(m.ID, res, err)
		})
	}
	return scan.Err()
}

func (s *Server) send(m message) {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.out.Write(append(b, '\n'))
}

func (s *Server) reply(id json.RawMessage, res any, err error) {
	if id == nil {
		id = json.RawMessage("null")
	}
	m := message{ID: id}
	if err != nil {
		var re *rpcError
		if !errors.As(err, &re) {
			re = toolError(err)
		}
		m.Error = re
	} else {
		m.Result, _ = json.Marshal(res)
	}
	s.send(m)
}

func toolError(err error) *rpcError {
	if errors.Is(err, context.Canceled) {
		return &rpcError{Code: codeCancelled, Message: "취소됨"}
	}
	var ae *tools.ArgError
	if errors.As(err, &ae) {
		return &rpcError{Code: codeParams, Message: err.Error()}
	}
	re := &rpcError{Code: codeTool, Message: err.Error()}
	var te *tools.Error
	if errors.As(err, &te) {
		re.Data = map[string]any{"code": te.Code}
	}
	return re
}

func (s *Server) answer(m message) {
	s.mu.Lock()
	ch := s.replies[string(m.ID)]
	delete(s.replies, string(m.ID))
	s.mu.Unlock()
	if ch != nil {
		ch <- m // buffered; late or unknown answers are dropped above
	}
}

func params(raw json.RawMessage, v any) error {
	if len(raw) == 0 || json.Unmarshal(raw, v) != nil {
		return &rpcError{Code: codeParams, Message: "params 형식 오류"}
	}
	return nil
}

func (s *Server) handle(m message) (any, error) {
	if m.Method == "initialize" {
		return s.initialize(m.Params)
	}
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	if !ready {
		return nil, errNotReady
	}
	switch m.Method {
	case "tool.plan":
		return s.plan(m.Params)
	case "cancel":
		return s.cancel(m.Params)
	case "session.reset":
		return s.reset(m.Params)
	case "mcp.register":
		return s.registerMCP(m.Params)
	}
	return nil, &rpcError{Code: codeMethod, Message: "지원하지 않는 호출 " + m.Method}
}

func (s *Server) initialize(raw json.RawMessage) (any, error) {
	var p struct {
		ProtocolVersion int    `json:"protocolVersion"`
		ClientVersion   string `json:"clientVersion"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.ProtocolVersion != ProtocolVersion || p.ClientVersion != s.opt.Version {
		return nil, &rpcError{Code: codeVersion,
			Message: fmt.Sprintf("코어 버전 불일치 · 코어 %s/규약 %d · 요청 %s/규약 %d", s.opt.Version, ProtocolVersion, p.ClientVersion, p.ProtocolVersion),
			Data:    map[string]any{"coreVersion": s.opt.Version, "protocolVersion": ProtocolVersion}}
	}
	names := append(tools.Names(), "external", "mcp")
	if s.opt.TestTools {
		names = append(names, "approval_probe")
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return map[string]any{"protocolVersion": ProtocolVersion, "coreVersion": s.opt.Version, "tools": names}, nil
}

type planParams struct {
	SessionID  string          `json:"sessionId"`
	RunID      string          `json:"runId"`
	Cwd        string          `json:"cwd"`
	Tool       string          `json:"tool"`
	Args       json.RawMessage `json:"args"`
	Fast       bool            `json:"fast"`
	Provider   string          `json:"provider"`
	Mode       string          `json:"mode"`
	Restricted bool            `json:"restricted"`
}

// external describes a tool that JavaScript still runs itself. The core only decides
// and asks; tool.run then returns once per approval.
type external struct {
	Name     string          `json:"name"`
	Label    string          `json:"label"`
	MCP      bool            `json:"mcp"`
	ReadOnly bool            `json:"readOnly"`
	Edits    bool            `json:"edits"`
	Preview  string          `json:"preview"`
	Args     json.RawMessage `json:"arguments"`
}

func deny(stage string, err error) map[string]any {
	d := map[string]any{"decision": permission.Deny, "stage": stage, "reason": err.Error()}
	var te *tools.Error
	if errors.As(err, &te) {
		d["code"] = te.Code
	}
	return d
}

func (s *Server) plan(raw json.RawMessage) (any, error) {
	var p planParams
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.SessionID == "" || p.RunID == "" {
		return nil, &rpcError{Code: codeParams, Message: "sessionId와 runId가 필요합니다"}
	}
	if p.Provider == "" {
		p.Provider = "ollama"
	}
	pl := &plan{id: rand.Text(), session: p.SessionID, run: p.RunID, label: p.Tool, expires: time.Now().Add(s.opt.PlanTTL)}
	answer := map[string]any{"planId": pl.id}
	if p.Tool == "approval_probe" && s.opt.TestTools {
		var a probeArgs
		if err := params(p.Args, &a); err != nil {
			return nil, err
		}
		pl.ask, pl.preview = true, a.Label
		pl.do = func(ctx context.Context) (tools.Output, error) { return s.probe(ctx, a) }
	} else {
		req, known := tools.Describe(p.Tool)
		args := p.Args
		if p.Tool == "external" {
			var e external
			if err := params(p.Args, &e); err != nil || e.Name == "" || e.Label == "" {
				return nil, &rpcError{Code: codeParams, Message: "external 인자 형식 오류"}
			}
			if _, own := tools.Describe(e.Name); own {
				return nil, &rpcError{Code: codeParams, Message: "코어 도구는 external로 승인할 수 없습니다"}
			}
			req, known = permission.Request{Tool: e.Name, MCP: e.MCP, ReadOnly: e.ReadOnly, Edits: e.Edits}, true
			pl.label, pl.preview, args = e.Label, e.Preview, e.Args
		}
		var call mcpCall
		var callArgs, callCfg *jscompat.Value
		var callDir string
		if p.Tool == "mcp" {
			var err error
			if call, callArgs, err = parseCall(p.Args); err != nil {
				return nil, err
			}
			req, pl.label = call.request()
			known, pl.mcp, pl.preview = true, true, string(call.Arguments)
			// Labels can be ambiguous (a__b + c, a + b__c), so the key has both names. It
			// also has the definition and the default folder: "always" does not cover another
			// server of that name, nor the same command run somewhere else.
			callCfg, callDir = s.serverConfig(call.Server)
			args, _ = json.Marshal(struct {
				mcpCall
				Config json.RawMessage `json:"config"`
				Dir    string          `json:"dir"`
			}{call, callCfg.Bytes(), callDir})
		}
		if !known {
			return deny("policy", errors.New("코어가 지원하지 않는 도구 "+p.Tool)), nil
		}
		req.Provider, req.Mode, req.Restricted = p.Provider, p.Mode, p.Restricted
		pl.edits = req.Edits
		pl.key = permission.ApprovalKey(p.Cwd, p.Provider, pl.label, args)
		decide := func(approved bool) (permission.Decision, error) {
			if req.Restricted { // these rules hold whatever the policy file says
				if d := permission.Decide(req, config.Policy{}, approved); d.Kind == permission.Deny {
					return d, errors.New(d.Reason)
				}
				var a struct {
					Path string `json:"path"`
				}
				if len(args) > 0 && json.Unmarshal(args, &a) != nil {
					return permission.Decision{}, errors.New("경로 오류")
				}
				if err := permission.RestrictedPath(p.Cwd, a.Path); err != nil {
					return permission.Decision{}, err
				}
			}
			policy, err := s.opt.Home.Policy(p.Provider)
			if err != nil {
				return permission.Decision{}, err
			}
			d := permission.Decide(req, policy, approved)
			if d.Kind == permission.Deny {
				return d, errors.New(d.Reason)
			}
			return d, nil
		}
		s.mu.Lock()
		approved := s.always[p.SessionID][pl.key]
		s.mu.Unlock()
		d, err := decide(approved)
		if err != nil {
			return deny("policy", err), nil
		}
		pl.ask = d.Kind == permission.Ask
		pl.recheck = func() error { _, err := decide(true); return err }
		if p.Tool == "external" {
			pl.do = func(context.Context) (tools.Output, error) { return tools.Output{}, nil }
		} else if pl.mcp {
			pl.do = func(ctx context.Context) (tools.Output, error) {
				return s.callMCP(ctx, call, callCfg, callArgs, func() { pl.duoEdits.Store(true) })
			}
		} else {
			ready, err := tools.Prepare(p.Tool, p.Cwd, p.Args, p.Fast)
			var ae *tools.ArgError
			if errors.As(err, &ae) {
				return nil, err
			}
			if err != nil {
				return deny("target", err), nil
			}
			pl.do = ready.Run
			if e := ready.Edit; e != nil {
				pl.preview, pl.writes = e.Path, true
				answer["edit"] = map[string]any{"path": e.Path, "before": e.Before, "after": e.After, "count": e.Count}
			}
		}
	}
	answer["decision"] = permission.Allow
	if pl.ask {
		answer["decision"] = permission.Ask
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, old := range s.plans {
		if now.After(old.expires) {
			delete(s.plans, id)
		}
	}
	if len(s.plans) >= maxPlans {
		return nil, &rpcError{Code: codePlan, Message: "대기 중인 계획이 너무 많습니다"}
	}
	if s.runs[pl.run] != nil {
		return nil, &rpcError{Code: codeParams, Message: "이미 실행 중인 runId"}
	}
	s.plans[pl.id] = pl
	return answer, nil
}

// begin consumes the plan in message order, so a plan can never run twice.
func (s *Server) begin(raw json.RawMessage) (func() (any, error), error) {
	var p struct {
		SessionID string `json:"sessionId"`
		PlanID    string `json:"planId"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pl := s.plans[p.PlanID]
	if !s.ready || pl == nil || pl.session != p.SessionID {
		return nil, &rpcError{Code: codePlan, Message: "사용할 수 없는 계획입니다"}
	}
	delete(s.plans, pl.id)
	if time.Now().After(pl.expires) {
		return nil, &rpcError{Code: codePlan, Message: "계획이 만료되었습니다"}
	}
	if s.runs[pl.run] != nil {
		return nil, &rpcError{Code: codePlan, Message: "이미 실행 중인 runId"}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	r := &run{session: pl.session, asking: pl.ask, cancel: cancel}
	s.runs[pl.run] = r
	return func() (any, error) {
		defer cancel()
		s.event(pl.run, r, "tool:start", nil)
		out, err := s.execute(ctx, pl)
		// A cancelled run does not report success, except for an edit that was already
		// made: the caller must know about it to show it and to undo it.
		if ctx.Err() != nil && (err != nil || !pl.writes) {
			err = context.Canceled
		}
		state := "success"
		if errors.Is(err, context.Canceled) {
			state = "cancelled"
		} else if err != nil {
			state = "error"
		}
		s.event(pl.run, r, "tool:end", map[string]any{"state": state})
		s.mu.Lock()
		delete(s.runs, pl.run)
		s.mu.Unlock()
		if errors.Is(err, context.Canceled) && out.Shell { // what the command printed before it was stopped
			return nil, &rpcError{Code: codeCancelled, Message: "취소됨", Data: map[string]any{"text": out.Text}}
		}
		if err != nil && pl.duoEdits.Load() { // the report of the sprint is lost, its edits are not
			if errors.Is(err, context.Canceled) {
				return nil, &rpcError{Code: codeCancelled, Message: "취소됨", Data: map[string]any{"text": "ERROR: Duo 작업을 취소했습니다." + mcp.PartialEdits}}
			}
			err = fmt.Errorf("%w%s", err, mcp.PartialEdits)
		}
		if err != nil {
			return nil, err
		}
		res := map[string]any{"text": out.Text}
		if out.Shell || pl.mcp {
			res["isError"] = out.Failed
		}
		return res, nil
	}, nil
}

func (s *Server) event(id string, r *run, kind string, extra map[string]any) {
	r.seq++ // only the goroutine that owns the run emits its events
	m := map[string]any{"runId": id, "seq": r.seq, "type": kind}
	for k, v := range extra {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	s.send(message{Method: "event", Params: b})
}

func (s *Server) execute(ctx context.Context, pl *plan) (tools.Output, error) {
	if pl.ask {
		if err := s.confirm(ctx, pl); err != nil {
			return tools.Output{}, err
		}
	}
	if pl.recheck != nil {
		if err := pl.recheck(); err != nil {
			return tools.Output{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return tools.Output{}, err
	}
	return pl.do(ctx)
}

func (s *Server) probe(ctx context.Context, a probeArgs) (tools.Output, error) {
	select {
	case <-time.After(time.Duration(a.DelayMS) * time.Millisecond):
	case <-ctx.Done():
		return tools.Output{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return tools.Output{}, ctx.Err()
	}
	s.probes++
	return tools.Output{Text: fmt.Sprintf("probe %d %s", s.probes, a.Label)}, nil
}

func (s *Server) confirm(ctx context.Context, pl *plan) error {
	s.mu.Lock()
	s.nextID++
	id, _ := json.Marshal(fmt.Sprintf("core-%d", s.nextID))
	ch := make(chan message, 1)
	s.replies[string(id)] = ch
	s.mu.Unlock()
	// An open question waits longer than an unused plan: the user may be away, and the
	// rules and the file are checked again before anything runs.
	b, _ := json.Marshal(map[string]any{"runId": pl.run, "planId": pl.id, "label": pl.label, "preview": pl.preview,
		"edits": pl.edits, "key": pl.key, "expiresInMs": s.opt.ConfirmTTL.Milliseconds()})
	s.send(message{ID: id, Method: "ui.confirm", Params: b})
	expire := time.NewTimer(s.opt.ConfirmTTL)
	defer expire.Stop()
	defer func() {
		s.mu.Lock()
		delete(s.replies, string(id))
		s.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-expire.C:
		return &rpcError{Code: codePlan, Message: "승인 시간이 지났습니다"}
	case m := <-ch:
		var a struct {
			Allow  bool   `json:"allow"`
			Always bool   `json:"always"`
			PlanID string `json:"planId"`
			Reason string `json:"reason"`
		}
		if m.Error != nil || json.Unmarshal(m.Result, &a) != nil || !a.Allow || a.PlanID != pl.id {
			return &rpcError{Code: codeDenied, Message: "거부됨", Data: map[string]any{"reason": a.Reason}}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := ctx.Err(); err != nil { // an answer that crossed a cancel or a reset
			return err
		}
		if a.Always && pl.key != "" {
			if s.always[pl.session] == nil {
				s.always[pl.session] = map[string]bool{}
			}
			s.always[pl.session][pl.key] = true
		}
		if r := s.runs[pl.run]; r != nil {
			r.asking = false
		}
		return nil
	}
}

// cancel drops unused plans and stops the active run. Repeating it is harmless.
func (s *Server) cancel(raw json.RawMessage) (any, error) {
	var p struct {
		RunID string `json:"runId"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, pl := range s.plans {
		if pl.run == p.RunID {
			delete(s.plans, id)
			n++
		}
	}
	if r := s.runs[p.RunID]; r != nil {
		r.cancel()
		n++
	}
	return map[string]any{"cancelled": n}, nil
}

// reset forgets the approvals and unused plans of a session, for a new conversation. An
// open question belongs to the old one, so its run is cancelled.
func (s *Server) reset(raw json.RawMessage) (any, error) {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, pl := range s.plans {
		if pl.session == p.SessionID {
			delete(s.plans, id)
			n++
		}
	}
	for _, r := range s.runs {
		if r.session == p.SessionID && r.asking {
			r.cancel()
			n++
		}
	}
	delete(s.always, p.SessionID)
	return map[string]any{"plans": n}, nil
}
