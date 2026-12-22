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
	"time"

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

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type Options struct {
	Version   string
	TestTools bool          // adds approval_probe, which never touches files
	PlanTTL   time.Duration // 0 means five minutes
}

type plan struct {
	id, session, run, cwd, tool, decision string
	read                                  tools.ReadArgs
	fast                                  bool
	probe                                 probeArgs
	expires                               time.Time
}

type probeArgs struct {
	Label   string `json:"label"`
	DelayMS int    `json:"delay_ms"`
}

type run struct {
	cancel context.CancelFunc
	seq    int
}

type Server struct {
	opt Options
	ctx context.Context

	writeMu sync.Mutex
	out     io.Writer

	mu      sync.Mutex
	ready   bool
	plans   map[string]*plan
	runs    map[string]*run
	replies map[string]chan message
	nextID  int
	probes  int
}

// Serve handles messages until in ends, then cancels whatever is still running.
func Serve(ctx context.Context, in io.Reader, out io.Writer, opt Options) error {
	if opt.PlanTTL == 0 {
		opt.PlanTTL = 5 * time.Minute
	}
	ctx, stop := context.WithCancel(ctx)
	s := &Server{opt: opt, ctx: ctx, out: out, plans: map[string]*plan{}, runs: map[string]*run{}, replies: map[string]chan message{}}
	var wg sync.WaitGroup
	defer wg.Wait()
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
		if m.Method != "tool.run" {
			res, err := s.handle(m)
			s.reply(m.ID, res, err)
			continue
		}
		start, err := s.begin(m.Params)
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
		return nil, &rpcError{Code: codeNotReady, Message: "initialize가 먼저 필요합니다"}
	}
	switch m.Method {
	case "tool.plan":
		return s.plan(m.Params)
	case "cancel":
		return s.cancel(m.Params)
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
	names := []string{"read_file"}
	if s.opt.TestTools {
		names = append(names, "approval_probe")
	}
	s.mu.Lock()
	s.ready = true
	s.mu.Unlock()
	return map[string]any{"protocolVersion": ProtocolVersion, "coreVersion": s.opt.Version, "tools": names}, nil
}

func (s *Server) plan(raw json.RawMessage) (any, error) {
	var p struct {
		SessionID string          `json:"sessionId"`
		RunID     string          `json:"runId"`
		Cwd       string          `json:"cwd"`
		Tool      string          `json:"tool"`
		Args      json.RawMessage `json:"args"`
		Fast      bool            `json:"fast"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if p.SessionID == "" || p.RunID == "" {
		return nil, &rpcError{Code: codeParams, Message: "sessionId와 runId가 필요합니다"}
	}
	pl := &plan{id: rand.Text(), session: p.SessionID, run: p.RunID, cwd: p.Cwd, tool: p.Tool, fast: p.Fast,
		expires: time.Now().Add(s.opt.PlanTTL)}
	switch {
	case p.Tool == "read_file":
		a, err := tools.ParseRead(p.Args)
		if err != nil {
			return nil, &rpcError{Code: codeParams, Message: err.Error()}
		}
		if err := tools.CheckRead(p.Cwd, a); err != nil {
			d := map[string]any{"decision": "deny", "reason": err.Error()}
			var te *tools.Error
			if errors.As(err, &te) {
				d["code"] = te.Code
			}
			return d, nil
		}
		pl.read, pl.decision = a, "allow"
	case p.Tool == "approval_probe" && s.opt.TestTools:
		if err := params(p.Args, &pl.probe); err != nil {
			return nil, err
		}
		pl.decision = "ask"
	default:
		return map[string]any{"decision": "deny", "reason": "코어가 지원하지 않는 도구 " + p.Tool}, nil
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
	return map[string]any{"decision": pl.decision, "planId": pl.id}, nil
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
	r := &run{cancel: cancel}
	s.runs[pl.run] = r
	return func() (any, error) {
		defer cancel()
		s.event(pl.run, r, "tool:start", nil)
		text, err := s.execute(ctx, pl)
		if ctx.Err() != nil {
			err = context.Canceled // a cancelled run never reports success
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
		if err != nil {
			return nil, err
		}
		return map[string]any{"text": text}, nil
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

func (s *Server) execute(ctx context.Context, pl *plan) (string, error) {
	if pl.decision == "ask" {
		if err := s.confirm(ctx, pl); err != nil {
			return "", err
		}
	}
	if pl.tool == "read_file" {
		return tools.ReadFile(ctx, pl.cwd, pl.read, pl.fast)
	}
	select { // approval_probe
	case <-time.After(time.Duration(pl.probe.DelayMS) * time.Millisecond):
	case <-ctx.Done():
		return "", ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	s.probes++
	return fmt.Sprintf("probe %d %s", s.probes, pl.probe.Label), nil
}

func (s *Server) confirm(ctx context.Context, pl *plan) error {
	s.mu.Lock()
	s.nextID++
	id, _ := json.Marshal(fmt.Sprintf("core-%d", s.nextID))
	ch := make(chan message, 1)
	s.replies[string(id)] = ch
	s.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"runId": pl.run, "planId": pl.id, "label": pl.tool, "preview": pl.probe.Label,
		"expiresInMs": max(0, time.Until(pl.expires).Milliseconds())})
	s.send(message{ID: id, Method: "ui.confirm", Params: b})
	expire := time.NewTimer(time.Until(pl.expires))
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
			PlanID string `json:"planId"`
			Reason string `json:"reason"`
		}
		if m.Error != nil || json.Unmarshal(m.Result, &a) != nil || !a.Allow || a.PlanID != pl.id {
			return &rpcError{Code: codeDenied, Message: "거부됨", Data: map[string]any{"reason": a.Reason}}
		}
		if time.Now().After(pl.expires) {
			return &rpcError{Code: codePlan, Message: "승인 시간이 지났습니다"}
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
