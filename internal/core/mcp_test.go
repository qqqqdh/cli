package core

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary also plays an MCP server that logs the calls it gets.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "mcp-server" {
		serveMCP(os.Args[2], len(os.Args) > 3)
		return
	}
	os.Exit(m.Run())
}

func serveMCP(log string, silent bool) {
	note := func(s string) {
		f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, s)
		f.Close()
	}
	note("start")
	defer note("end")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name, ProtocolVersion string
				Arguments             struct {
					Finished int
					Then     string
				}
				Meta struct{ ProgressToken string } `json:"_meta"`
			}
		}
		json.Unmarshal(in.Bytes(), &m)
		result := ""
		switch m.Method {
		case "notifications/cancelled":
			note("cancelled")
		case "initialize":
			if !silent {
				result = fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"t","version":"1"}}`, m.Params.ProtocolVersion)
			}
		case "tools/list":
			result = `{"tools":[{"name":"t","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}}]}`
		case "tools/call":
			note("call " + m.Params.Name)
			if a := m.Params.Arguments; a.Then != "" { // plays the duo server
				fmt.Printf(`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":%q,"progress":%d}}`+"\n", m.Params.Meta.ProgressToken, a.Finished)
				if a.Then == "exit" {
					time.Sleep(200 * time.Millisecond) // the client handles the notification first
					return
				}
			} else if m.Params.Name != "hang" {
				result = `{"content":[{"type":"text","text":"ok"}]}`
			}
		}
		if result != "" {
			fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", m.ID, result)
		}
	}
}

func logged(log string) string { b, _ := os.ReadFile(log); return string(b) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

// answer returns the reply to id and skips events and status messages before it.
func (b *box) answer(id any) map[string]any {
	b.t.Helper()
	for {
		if m := b.next(); m["id"] == id {
			return m
		}
	}
}

func (b *box) register(flags ...string) (log string) {
	b.t.Helper()
	log = filepath.Join(b.home, "server.log")
	b.send(map[string]any{"id": "reg", "method": "mcp.register", "params": map[string]any{"cwd": b.cwd, "directToolLimit": 20, "maxDirectTools": 30,
		"servers": map[string]any{"s": map[string]any{"command": os.Args[0], "args": append([]string{"mcp-server", log}, flags...)}}}})
	if m := b.answer("reg"); m["error"] != nil {
		b.t.Fatal(m)
	}
	return log
}

func call(tool string) map[string]any {
	return map[string]any{"server": "s", "tool": tool, "arguments": map[string]any{}, "direct": true}
}

func (b *box) start(session string, plan map[string]any) {
	b.send(map[string]any{"id": "run", "method": "tool.run", "params": map[string]any{"sessionId": session, "planId": plan["planId"]}})
}

func TestMCPCancelReachesTheServer(t *testing.T) {
	b := open(t)
	log := b.register()
	b.start("s", b.plan("s", "mcp", call("hang"), "auto"))
	waitFor(t, "호출이 전달되지 않음", func() bool { return strings.Contains(logged(log), "call hang") })
	b.send(map[string]any{"id": "c", "method": "cancel", "params": map[string]any{"runId": "r"}})
	if m := b.answer("run"); !failed(m, codeCancelled) {
		t.Fatal(m)
	}
	waitFor(t, "취소 알림 없음", func() bool { return strings.Contains(logged(log), "cancelled") })
	b.start("s", b.plan("s", "mcp", call("t"), "auto"))
	if m := b.answer("run"); !contains(m, map[string]any{"result": map[string]any{"text": "ok", "isError": false}}) {
		t.Fatal(m)
	}
}

// A server that never answers must not hold up other requests, and cancelling the call
// that waits for it ends the call.
func TestMCPStartDoesNotBlock(t *testing.T) {
	b := open(t)
	log := b.register("silent")
	b.send(map[string]any{"id": "con", "method": "mcp.connect", "params": map[string]any{"name": "s"}})
	b.start("s", b.plan("s", "mcp", call("t"), "auto"))
	b.file("a.txt", "x")
	b.send(map[string]any{"id": "c", "method": "cancel", "params": map[string]any{"runId": "r"}})
	if m := b.answer("run"); !failed(m, codeCancelled) {
		t.Fatal(m)
	}
	b.send(map[string]any{"id": "close", "method": "mcp.close", "params": map[string]any{}})
	for left := 2; left > 0; { // the waiting connect ends too
		switch m := b.next(); m["id"] {
		case "con":
			if !failed(m, codeTool) {
				t.Fatal(m)
			}
			left--
		case "close":
			left--
		}
	}
	if s := logged(log); strings.Contains(s, "call") {
		t.Fatal(s)
	}
}

func TestLeavingEndsMCPServers(t *testing.T) {
	b := open(t)
	log := b.register()
	b.start("s", b.plan("s", "mcp", call("hang"), "auto"))
	waitFor(t, "호출이 전달되지 않음", func() bool { return strings.Contains(logged(log), "call hang") })
	b.in.Close()
	go func() {
		for range b.out {
		}
	}()
	select {
	case <-b.end:
	case <-time.After(8 * time.Second):
		t.Fatal("끝나지 않음")
	}
	if s := logged(log); !strings.HasSuffix(s, "end\n") {
		t.Fatal(s)
	}
}

// "a__b" + "c" and "a" + "b__c" have the same label. Approving one is not approving the other.
func TestMCPApprovalNamesTheServer(t *testing.T) {
	b := open(t)
	b.register()
	plan := func(server, tool, session string) map[string]any {
		return b.plan(session, "mcp", map[string]any{"server": server, "tool": tool, "direct": true}, "ask")
	}
	always := func() map[string]any { return map[string]any{"allow": true, "always": true} }
	b.run("s", plan("a__b", "c", "s"), always)
	for _, c := range []struct{ server, tool, session, want string }{
		{"a__b", "c", "s", "allow"}, {"a", "b__c", "s", "ask"}, {"a__b", "c", "other", "ask"},
	} {
		if p := plan(c.server, c.tool, c.session); p["decision"] != c.want {
			t.Fatal(c, p)
		}
	}
}

// A new conversation ends an open question, and its late answer changes nothing.
func TestResetEndsMCPQuestion(t *testing.T) {
	b := open(t)
	log := b.register()
	b.start("s", b.plan("s", "mcp", call("t"), "ask"))
	var q map[string]any
	for q = b.next(); q["method"] != "ui.confirm"; q = b.next() {
	}
	b.send(map[string]any{"id": "reset", "method": "session.reset", "params": map[string]any{"sessionId": "s"}})
	b.send(map[string]any{"id": q["id"], "result": map[string]any{"allow": true, "planId": q["params"].(map[string]any)["planId"]}})
	if m := b.answer("run"); !failed(m, codeCancelled) {
		t.Fatal(m)
	}
	time.Sleep(100 * time.Millisecond)
	if s := logged(log); s != "" {
		t.Fatal(s)
	}
}

// A plan and a remembered approval belong to the definition that was there at the time.
func TestMCPApprovalEndsWithTheDefinition(t *testing.T) {
	for _, direct := range []bool{true, false} {
		b := open(t)
		log := b.register()
		c := call("t")
		c["direct"] = direct
		always := func() map[string]any { return map[string]any{"allow": true, "always": true} }
		if m := b.run("s", b.plan("s", "mcp", c, "ask"), always); m["error"] != nil {
			t.Fatal(m)
		}
		// The same definition again keeps the approval, but not a plan made before.
		for _, flags := range [][]string{nil, {"silent"}} {
			p := b.plan("s", "mcp", c, "auto")
			b.register(flags...)
			if m := b.run("s", p, nil); !failed(m, codePlan) {
				t.Fatal(m)
			}
		}
		if p := b.plan("s", "mcp", c, "ask"); p["decision"] != "ask" {
			t.Fatal(p)
		}
		b.register()
		if p := b.plan("s", "mcp", c, "ask"); p["decision"] != "allow" {
			t.Fatal(p)
		}
		if s := logged(log); strings.Count(s, "call") != 1 || strings.Count(s, "start") != 1 {
			t.Fatal(s) // one call, and no refused plan started a server
		}
	}
}

// The same definition in another default folder is another server: a relative command,
// argument or cwd means something else there.
func TestMCPApprovalEndsWithTheFolder(t *testing.T) {
	for _, direct := range []bool{true, false} {
		for _, own := range []string{"", "sub"} { // cwd of the server itself
			b := open(t)
			c := call("t")
			c["direct"] = direct
			register := func(dir string) (log string) {
				cfg := map[string]any{"command": os.Args[0], "args": []string{"mcp-server", "server.log"}}
				if own != "" {
					cfg["cwd"] = own
				}
				if err := os.MkdirAll(filepath.Join(dir, own), 0o700); err != nil {
					t.Fatal(err)
				}
				b.send(map[string]any{"id": "reg", "method": "mcp.register", "params": map[string]any{"cwd": dir, "servers": map[string]any{"s": cfg}}})
				if m := b.answer("reg"); m["error"] != nil {
					t.Fatal(m)
				}
				return filepath.Join(dir, own, "server.log")
			}
			closeAll := func() {
				b.send(map[string]any{"id": "close", "method": "mcp.close", "params": map[string]any{}})
				if m := b.answer("close"); m["error"] != nil {
					t.Fatal(m)
				}
			}
			dirA, dirB := filepath.Join(b.home, "a"), filepath.Join(b.home, "b")
			logA := register(dirA)
			always := func() map[string]any { return map[string]any{"allow": true, "always": true} }
			if m := b.run("s", b.plan("s", "mcp", c, "ask"), always); m["error"] != nil {
				t.Fatal(m)
			}
			before, after := b.plan("s", "mcp", c, "auto"), b.plan("s", "mcp", c, "auto")
			closeAll()
			if m := b.run("s", before, nil); !failed(m, codePlan) { // nothing is registered
				t.Fatal(m)
			}
			logB := register(dirB)
			if m := b.run("s", after, nil); !failed(m, codePlan) { // registered elsewhere
				t.Fatal(m)
			}
			p := b.plan("s", "mcp", c, "ask")
			if p["decision"] != "ask" {
				t.Fatal(p)
			}
			if m := b.run("s", p, func() map[string]any { return map[string]any{"allow": false} }); !failed(m, codeDenied) {
				t.Fatal(m)
			}
			closeAll()
			if s := logged(logB); s != "" {
				t.Fatal(s) // neither started nor called
			}
			register(dirA)
			if p := b.plan("s", "mcp", c, "ask"); p["decision"] != "allow" {
				t.Fatal(p)
			}
			if s := logged(logA); strings.Count(s, "call") != 1 || strings.Count(s, "start") != 1 {
				t.Fatal(s)
			}
		}
	}
}

// Edits of a sprint outlive its report, so the caller hears about them when the sprint is
// cancelled or its server is lost. Nothing is claimed when no file can have changed.
func TestStoppedSprintTellsAboutItsEdits(t *testing.T) {
	for _, c := range []struct {
		builtin, tool string
		finished      int
		then          string
		note          bool
	}{
		{"duo", "duo_sprint", 2, "wait", true}, {"duo", "duo_sprint", 4, "wait", true}, {"duo", "duo_sprint", 1, "wait", false},
		{"duo", "duo_plan", 2, "wait", false}, {"", "duo_sprint", 2, "wait", false},
		{"duo", "duo_sprint", 2, "exit", true}, {"duo", "duo_sprint", 1, "exit", false}, {"", "duo_sprint", 2, "exit", false},
	} {
		b := open(t)
		log := filepath.Join(b.home, "server.log")
		cfg := map[string]any{"command": os.Args[0], "args": []string{"mcp-server", log}}
		if c.builtin != "" {
			cfg["builtin"] = c.builtin
		}
		b.send(map[string]any{"id": "reg", "method": "mcp.register", "params": map[string]any{"cwd": b.cwd, "duoTimeoutMs": 60000, "servers": map[string]any{"s": cfg}}})
		b.answer("reg")
		b.start("s", b.plan("s", "mcp", map[string]any{"server": "s", "tool": c.tool, "arguments": map[string]any{"finished": c.finished, "then": c.then}}, "auto"))
		code := codeTool
		if c.then == "wait" {
			code = codeCancelled
			waitFor(t, "호출이 전달되지 않음", func() bool { return strings.Contains(logged(log), "call") })
			time.Sleep(200 * time.Millisecond) // for the notification
			b.send(map[string]any{"id": "c", "method": "cancel", "params": map[string]any{"runId": "r"}})
		}
		m := b.answer("run")
		text, _ := json.Marshal(m["error"])
		if !failed(m, code) || strings.Contains(string(text), "diff를 확인하세요") != c.note || !c.note && strings.Contains(string(text), `"data"`) {
			t.Error(c, string(text))
		}
	}
}
