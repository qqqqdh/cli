package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/tools"
)

// mcpCall is one call of a tool of an MCP server. Direct tells how the model named it:
// as a tool of its own, or through mcp_call_tool.
type mcpCall struct {
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Direct    bool            `json:"direct"`
}

func (c mcpCall) request() (permission.Request, string) {
	if c.Direct {
		label := "mcp__" + c.Server + "__" + c.Tool
		return permission.Request{Tool: label, MCP: true}, label
	}
	return permission.Request{Tool: "mcp_call_tool"}, c.Server + "/" + c.Tool
}

func parseCall(raw json.RawMessage) (c mcpCall, args *jscompat.Value, err error) {
	bad := &rpcError{Code: codeParams, Message: "mcp 인자 형식 오류"}
	if params(raw, &c) != nil || c.Server == "" || c.Tool == "" {
		return c, nil, bad
	}
	if len(c.Arguments) == 0 {
		c.Arguments = json.RawMessage("{}")
	}
	if args, err = jscompat.Parse(c.Arguments); err != nil || args.Kind() != jscompat.Object {
		return c, nil, bad
	}
	return c, args, nil
}

func (s *Server) manager() *mcp.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mcp
}

// serverConfig is the definition of a server now, or nil if there is none, and the folder
// where servers run by default. mcp.close and a new mcp.register can change that folder.
func (s *Server) serverConfig(name string) (cfg *jscompat.Value, dir string) {
	if m := s.manager(); m != nil {
		v, _ := m.Server(name)
		return v.Config, m.Dir()
	}
	return nil, ""
}

// callMCP calls the server that had the definition cfg when the plan was made. Approval
// was given for that one, not for whatever has its name later. edited is called when the
// built-in duo server starts to edit files.
func (s *Server) callMCP(ctx context.Context, c mcpCall, cfg, args *jscompat.Value, edited func()) (tools.Output, error) {
	if cfg == nil {
		return tools.Output{}, unknownServer(c.Server)
	}
	var progress func(mcp.Progress)
	if cfg.Get("builtin").Text() == "duo" {
		progress = func(p mcp.Progress) {
			if mcp.Editing(c.Tool, int(p.Progress)) {
				edited()
			}
		}
	}
	var r mcp.Result
	err := mcp.ErrReplaced // also after mcp.close
	if m := s.manager(); m != nil {
		r, err = m.CallOnly(ctx, c.Server, cfg, c.Tool, args, progress)
	}
	if errors.Is(err, mcp.ErrReplaced) {
		err = &rpcError{Code: codePlan, Message: fmt.Sprintf("MCP 서버 '%s'의 설정이 바뀌어 호출하지 않았습니다. 다시 요청하세요.", c.Server)}
	}
	return tools.Output{Text: r.Text, Failed: r.IsError}, err
}

func unknownServer(name string) error {
	return fmt.Errorf("MCP 서버 '%s'가 설정되어 있지 않습니다.", name)
}

// registerMCP adds or replaces servers without starting them. The first call after the
// start or after mcp.close also sets the limits.
func (s *Server) registerMCP(raw json.RawMessage) (any, error) {
	var p struct {
		Servers     json.RawMessage `json:"servers"`
		Cwd         string          `json:"cwd"`
		DirectLimit int             `json:"directToolLimit"`
		MaxDirect   int             `json:"maxDirectTools"`
		IdleMS      float64         `json:"idleMs"`
		DuoMS       float64         `json:"duoTimeoutMs"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	servers, err := jscompat.Parse(p.Servers)
	if err != nil || servers.Kind() != jscompat.Object || !filepath.IsAbs(p.Cwd) {
		return nil, &rpcError{Code: codeParams, Message: "servers와 cwd를 확인하세요"}
	}
	m := s.manager()
	if m == nil {
		limit := func(n int) int { // here 0 means none, for the manager it means the default
			if n <= 0 {
				return -1
			}
			return n
		}
		ms := func(x float64) time.Duration { return time.Duration(x * float64(time.Millisecond)) }
		m = mcp.New(mcp.Options{
			CacheDir: filepath.Join(s.opt.Home.Dir(), "mcp-cache"), Dir: p.Cwd,
			DirectLimit: limit(p.DirectLimit), MaxDirect: limit(p.MaxDirect),
			Idle: ms(p.IdleMS), DuoTimeout: ms(p.DuoMS), CatalogVersion: mcp.DuoVersion,
			OnStatus: func(m *mcp.Manager, v mcp.Server) { s.publish(m, v.Name) },
		})
		s.mu.Lock()
		s.mcp = m
		s.mu.Unlock()
	}
	for _, name := range servers.Keys() {
		m.Register(name, servers.Get(name))
	}
	s.publish(m, servers.Keys()...)
	return map[string]any{}, nil
}

// publish tells the other side how servers are now. The state is read again under the
// lock, so a later message never carries an older state.
func (s *Server) publish(m *mcp.Manager, names ...string) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.manager() != m {
		return // closed meanwhile
	}
	list := []any{}
	for _, name := range names {
		v, ok := m.Server(name)
		if !ok {
			continue
		}
		defs := make([]*jscompat.Value, len(v.Tools))
		for i, t := range v.Tools {
			defs[i] = t.Definition
		}
		list = append(list, map[string]any{"name": v.Name, "status": v.Status, "error": v.Error, "cached": v.Cached, "tools": defs})
	}
	b, err := json.Marshal(map[string]any{"servers": list, "modes": m.Modes()})
	if err == nil {
		s.send(message{Method: "mcp.status", Params: b})
	}
}

// beginMCP prepares the requests that may wait for a server.
func (s *Server) beginMCP(method string, raw json.RawMessage) (func() (any, error), error) {
	var p struct {
		Name string `json:"name"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	s.mu.Lock()
	ready, m := s.ready, s.mcp
	if ready && method == "mcp.close" {
		s.mcp = nil // servers registered from now on belong to a new manager
	}
	s.mu.Unlock()
	if !ready {
		return nil, errNotReady
	}
	return func() (any, error) {
		done := map[string]any{}
		switch {
		case m == nil && method == "mcp.connect":
			return nil, unknownServer(p.Name)
		case m == nil:
			return done, nil
		case method == "mcp.close":
			m.Close()
			return done, nil
		case method == "mcp.stop":
			m.Stop(p.Name)
		case method == "mcp.disconnect":
			m.Disconnect(p.Name)
		default:
			err := m.Ensure(s.ctx, p.Name)
			s.publish(m, p.Name)
			if err != nil {
				return nil, err
			}
			return done, nil
		}
		s.publish(m, p.Name)
		return done, nil
	}, nil
}

// closeMCP ends every server when the other side has left.
func (s *Server) closeMCP() {
	if m := s.manager(); m != nil {
		m.Close()
	}
}
