// Package coreclient talks to the core over the contract in contract/README.md.
// It lets a Go screen use exactly the messages the JavaScript UI uses.
package coreclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/qqqqdh/ollacode/internal/core"
)

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Cancelled and Denied mirror the codes in contract/README.md.
func Cancelled(err error) bool { var e *Error; return errors.As(err, &e) && e.Code == -32004 }
func Denied(err error) bool    { var e *Error; return errors.As(err, &e) && e.Code == -32005 }

type Event struct {
	RunID string `json:"runId"`
	Seq   int    `json:"seq"`
	Type  string `json:"type"`
	State string `json:"state"`
}

type Confirm struct {
	RunID   string `json:"runId"`
	PlanID  string `json:"planId"`
	Label   string `json:"label"`
	Preview string `json:"preview"`
}

type Plan struct {
	Decision string `json:"decision"`
	PlanID   string `json:"planId"`
	Reason   string `json:"reason"`
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type Client struct {
	// OnEvent and OnConfirm run on the reading goroutine and must not block.
	OnEvent   func(Event)
	OnConfirm func(c Confirm, answer func(allow bool))

	session string
	out     io.WriteCloser
	writeMu sync.Mutex
	mu      sync.Mutex
	next    int
	pending map[string]chan message
	lost    bool
}

// InProcess serves the core on a goroutine and connects to it.
func InProcess(ctx context.Context, version string, testTools bool, c *Client) error {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		err := core.Serve(ctx, inR, outW, core.Options{Version: version, TestTools: testTools})
		inR.CloseWithError(io.ErrClosedPipe)
		outW.CloseWithError(err)
	}()
	c.session, c.out, c.pending = "preview", inW, map[string]chan message{}
	go c.read(outR)
	return c.call("initialize", map[string]any{"protocolVersion": core.ProtocolVersion, "clientVersion": version}, nil)
}

func (c *Client) Close() { c.out.Close() }

func (c *Client) read(r io.Reader) {
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 32<<20)
	for scan.Scan() {
		var m message
		if json.Unmarshal(scan.Bytes(), &m) != nil {
			break
		}
		switch m.Method {
		case "event":
			var e Event
			if json.Unmarshal(m.Params, &e) == nil && c.OnEvent != nil {
				c.OnEvent(e)
			}
		case "ui.confirm":
			var q Confirm
			json.Unmarshal(m.Params, &q)
			var once sync.Once
			answer := func(allow bool) {
				once.Do(func() {
					b, _ := json.Marshal(map[string]any{"allow": allow, "planId": q.PlanID})
					c.send(message{ID: m.ID, Result: b})
				})
			}
			if c.OnConfirm == nil {
				go answer(false)
			} else {
				c.OnConfirm(q, answer)
			}
		case "":
			c.mu.Lock()
			ch := c.pending[string(m.ID)]
			delete(c.pending, string(m.ID))
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lost = true
	for id, ch := range c.pending {
		ch <- message{Error: &Error{Message: "Go 코어 연결 끊김"}}
		delete(c.pending, id)
	}
}

func (c *Client) send(m message) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.out.Write(append(b, '\n'))
	return err
}

func (c *Client) call(method string, params, result any) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.lost {
		c.mu.Unlock()
		return &Error{Message: "Go 코어 연결 끊김"}
	}
	c.next++
	id := json.RawMessage(fmt.Sprint(c.next))
	c.pending[string(id)] = ch
	c.mu.Unlock()
	if err := c.send(message{ID: id, Method: method, Params: p}); err != nil {
		return err
	}
	m := <-ch
	if m.Error != nil {
		return m.Error
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(m.Result, result)
}

func (c *Client) Plan(runID, cwd, tool string, args any) (p Plan, err error) {
	err = c.call("tool.plan", map[string]any{"sessionId": c.session, "runId": runID, "cwd": cwd, "tool": tool, "args": args}, &p)
	return
}

func (c *Client) Run(planID string) (string, error) {
	var r struct{ Text string }
	err := c.call("tool.run", map[string]any{"sessionId": c.session, "planId": planID}, &r)
	return r.Text, err
}

func (c *Client) Cancel(runID string) error {
	return c.call("cancel", map[string]any{"runId": runID}, nil)
}
