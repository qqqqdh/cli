package core

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
)

type client struct {
	t   *testing.T
	in  *io.PipeWriter
	out chan map[string]any
	end chan error
}

func dial(t *testing.T, opt Options) *client {
	t.Helper()
	opt.Version = "1.2.3"
	if opt.Home == "" {
		opt.Home = config.Home(t.TempDir())
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &client{t: t, in: inW, out: make(chan map[string]any, 100), end: make(chan error, 1)}
	go func() {
		err := Serve(t.Context(), inR, outW, opt)
		outW.Close()
		c.end <- err
	}()
	go func() {
		defer close(c.out)
		sc := bufio.NewScanner(outR)
		sc.Buffer(nil, maxMessage)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				c.out <- m
			}
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *client) send(m map[string]any) {
	c.t.Helper()
	m["jsonrpc"] = "2.0"
	b, _ := json.Marshal(m)
	if _, err := c.in.Write(append(b, '\n')); err != nil {
		c.t.Fatal(err)
	}
}

func (c *client) next() map[string]any {
	c.t.Helper()
	select {
	case m, ok := <-c.out:
		if !ok {
			c.t.Fatal("연결 종료")
		}
		return m
	case <-time.After(30 * time.Second): // starting PowerShell on a busy computer took more than 5
		c.t.Fatal("응답 없음")
	}
	return nil
}

func (c *client) init() {
	c.t.Helper()
	c.send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientVersion": "1.2.3"}})
	if m := c.next(); m["error"] != nil {
		c.t.Fatal(m)
	}
}

// contains reports whether got has everything in want. A nil in want means absent.
func contains(got, want any) bool {
	w, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(got, want)
	}
	g, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range w {
		if !contains(g[k], v) {
			return false
		}
	}
	return true
}

func TestContractExamples(t *testing.T) {
	raw, err := os.ReadFile("../../contract/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name  string
		Raw   bool
		Steps []struct {
			Send      any
			Unordered bool
			Expect    []any
		}
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	os.WriteFile(filepath.Join(cwd, "sample.txt"), []byte("한글\r\nb"), 0o600)
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			c := dial(t, Options{TestTools: true})
			if !tc.Raw {
				c.init()
			}
			vars := map[string]string{"$cwd": cwd, "$version": "1.2.3"}
			var fill func(any) any
			fill = func(v any) any {
				switch v := v.(type) {
				case string:
					if s, ok := vars[v]; ok {
						return s
					}
				case map[string]any:
					out := map[string]any{}
					for k, x := range v {
						out[k] = fill(x)
					}
					return out
				}
				return v
			}
			for i, step := range tc.Steps {
				c.send(fill(step.Send).(map[string]any))
				left := step.Expect
				for len(left) > 0 {
					got := c.next()
					if res, ok := got["result"].(map[string]any); ok && res["planId"] != nil {
						vars["$plan"] = res["planId"].(string)
					}
					hit := -1
					for j, want := range left {
						if contains(got, fill(want)) {
							hit = j
							break
						}
						if !step.Unordered {
							break
						}
					}
					if hit < 0 {
						t.Fatalf("단계 %d: %v 를 기대했지만 %v", i, left, got)
					}
					left = append(append([]any{}, left[:hit]...), left[hit+1:]...)
				}
			}
		})
	}
}

func (c *client) probe(run, label string, delay int) string {
	c.t.Helper()
	c.send(map[string]any{"id": "p" + run, "method": "tool.plan", "params": map[string]any{"sessionId": "s", "runId": run, "cwd": "", "tool": "approval_probe",
		"args": map[string]any{"label": label, "delay_ms": delay}}})
	return c.next()["result"].(map[string]any)["planId"].(string)
}

func TestExpiry(t *testing.T) {
	c := dial(t, Options{TestTools: true, PlanTTL: 40 * time.Millisecond})
	c.init()
	stale := c.probe("a", "x", 0)
	time.Sleep(60 * time.Millisecond)
	c.send(map[string]any{"id": 9, "method": "tool.run", "params": map[string]any{"sessionId": "s", "planId": stale}})
	if m := c.next(); !contains(m, map[string]any{"error": map[string]any{"code": float64(codePlan)}}) {
		t.Fatal(m)
	}
	waiting := c.probe("b", "x", 0)
	c.send(map[string]any{"id": 10, "method": "tool.run", "params": map[string]any{"sessionId": "s", "planId": waiting}})
	for {
		m := c.next()
		if m["id"] == float64(10) {
			if !contains(m, map[string]any{"error": map[string]any{"code": float64(codePlan)}}) {
				t.Fatal(m)
			}
			return
		}
	}
}

func TestDisconnectStopsWaitingApproval(t *testing.T) {
	c := dial(t, Options{TestTools: true})
	c.init()
	id := c.probe("a", "x", 0)
	c.send(map[string]any{"id": 9, "method": "tool.run", "params": map[string]any{"sessionId": "s", "planId": id}})
	c.next()
	c.next()
	c.in.Close()
	select {
	case err := <-c.end:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("연결이 끊겨도 끝나지 않음")
	}
	for m := range c.out {
		if strings.Contains(string(must(json.Marshal(m))), "probe 1") {
			t.Fatal("승인 없이 실행됨")
		}
	}
}

func must(b []byte, err error) []byte { return b }
