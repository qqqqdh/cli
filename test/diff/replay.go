package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Some dynamic port ranges include ports blocked by the Fetch standard.
// Pick a usable listener before running either tree, never retry a failed test.
func fetchPort(port int) bool {
	switch port {
	case 1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080:
		return false
	}
	return port >= 1024
}

func mockServer(handler http.Handler) (*httptest.Server, error) {
	for range 32 {
		s := httptest.NewUnstartedServer(handler)
		if fetchPort(s.Listener.Addr().(*net.TCPAddr).Port) {
			s.Start()
			return s, nil
		}
		s.Listener.Close()
	}
	return nil, fmt.Errorf("no Fetch-compatible local port")
}

type fixture struct {
	Name, Prompt, Provider string
	Turns                  []any
	Messages               []row
	Answers                []string
}

func (t tree) replay(bridge string) ([]row, error) {
	name := "ollama"
	if bridge != "" {
		name = "desktop"
	}
	data, err := os.ReadFile(filepath.Join(t.here, name+"-fixtures.json"))
	if err != nil {
		return nil, err
	}
	var cases []fixture
	if err = json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		return nil, fmt.Errorf("invalid %s fixtures: %v", name, err)
	}
	var results []row
	for i, f := range cases {
		if len(f.Turns) == 0 {
			return nil, fmt.Errorf("no turns: %s", f.Name)
		}
		cwd, env, err := t.box(fmt.Sprintf("%s-%03d", name, i))
		if err != nil {
			return nil, err
		}
		r, err := t.one(f, bridge, cwd, env)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", t.kind, f.Name, err)
		}
		results = append(results, r)
	}
	return results, nil
}

func (t tree) one(f fixture, bridge, cwd string, env []string) (row, error) {
	var mu sync.Mutex
	seen := []any{}
	srv, err := mockServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/api/show":
			caps := []string{"completion", "tools"}
			if bridge == "" {
				caps = append(caps, "thinking")
			}
			enc.Encode(row{"capabilities": caps, "model_info": row{}})
			return
		case "/api/chat":
		default:
			if bridge == "" && r.URL.Path != "/api/tags" {
				http.Error(w, "{}", 404)
				return
			}
			fmt.Fprint(w, "{\"models\":[{\"name\":\"mock:1\"}]}")
			return
		}
		var req struct {
			Messages []row
			Tools    []struct{ Function struct{ Name string } }
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			http.Error(w, "{}", 400)
			return
		}
		if len(req.Messages) == 0 {
			enc.Encode(row{"done": true})
			return
		}
		msgs := slices.DeleteFunc(req.Messages, func(m row) bool { return m["role"] == "system" })
		mu.Lock()
		defer mu.Unlock()
		turn := f.Turns[min(len(seen), len(f.Turns)-1)]
		tokens := 1
		if bridge == "" {
			names := []string{}
			for _, tool := range req.Tools {
				names = append(names, tool.Function.Name)
			}
			seen = append(seen, row{"messages": msgs, "tools": names})
			tokens = 10
		} else {
			seen = append(seen, msgs)
		}
		if fail, ok := turn.(row); ok {
			w.WriteHeader(int(fail["status"].(float64)))
			enc.Encode(fail["body"])
			return
		}
		for _, part := range turn.([]any) {
			m := part.(row)
			if bridge == "" {
				m["done"] = false
			}
			enc.Encode(m)
		}
		enc.Encode(row{"message": row{"role": "assistant", "content": ""}, "done": true, "prompt_eval_count": tokens, "eval_count": max(1, tokens/2)})
	}))
	if err != nil {
		return nil, err
	}
	defer srv.Close()
	config := filepath.Join(filepath.Dir(cwd), "home", ".ollacode")
	if err := os.Mkdir(config, 0700); err != nil {
		return nil, err
	}
	cfg, _ := json.Marshal(row{"ollamaHost": srv.URL, "model": "mock:1", "showStats": false})
	if err := os.WriteFile(filepath.Join(config, "config.json"), cfg, 0600); err != nil {
		return nil, err
	}
	sample := "한글\r\n둘째"
	timeout := 90 * time.Second
	entry := filepath.Join(t.dir, "bin", "ollacode.js")
	if t.kind == "go" {
		entry = filepath.Join(t.dir, "test", "legacy.mjs")
	}
	args := []string{entry, "--no-mcp", "-p", f.Prompt}
	if bridge != "" {
		timeout = 30 * time.Second
		sample = "한글"
		args = []string{bridge}
		env = append(env, "OLLACODE_HOME="+t.dir)
	}
	if err := os.WriteFile(filepath.Join(cwd, "a.txt"), []byte(sample), 0600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", args...)
	var stderr, stdout bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stderr = cwd, env, &stderr
	result := row{"name": f.Name}
	if bridge == "" {
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			return nil, err
		}
		result["out"] = stdout.String()
	} else {
		flow, err := desktop(cmd, f, cwd)
		if err != nil {
			return nil, err
		}
		result["flow"] = flow
		files := map[string]string{}
		entries, err := os.ReadDir(cwd)
		if err != nil {
			return nil, err
		}
		for _, d := range entries {
			if d.Name() == ".ollacode" {
				continue
			}
			b, e := os.ReadFile(filepath.Join(cwd, d.Name()))
			if e != nil {
				return nil, e
			}
			files[d.Name()] = base64.StdEncoding.EncodeToString(b)
		}
		result["files"] = files
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	result["code"] = cmd.ProcessState.ExitCode()
	result["err"] = stderr.String()
	mu.Lock()
	if len(seen) == 0 && f.Provider != "none" {
		mu.Unlock()
		return nil, fmt.Errorf("no chat request at %s: %s", srv.URL, stderr.String())
	}
	result["seen"] = seen
	b, err := json.Marshal(result)
	mu.Unlock()
	if err != nil {
		return nil, err
	}
	escaped := func(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }
	text := strings.NewReplacer(escaped(escaped(cwd)), "<CWD>", escaped(cwd), "<CWD>", srv.URL, "<HOST>").Replace(string(b))
	var normalized row
	err = json.Unmarshal([]byte(text), &normalized)
	return normalized, err
}

func desktop(cmd *exec.Cmd, f fixture, cwd string) ([]row, error) {
	if f.Provider == "" {
		f.Provider = "ollama"
	}
	if f.Messages == nil {
		f.Messages = []row{{"role": "user", "content": "시작"}}
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	defer cmd.Wait()
	if err = json.NewEncoder(in).Encode(row{"provider": f.Provider, "messages": f.Messages, "duo": nil, "mcpPath": filepath.Join(cwd, "none.exe")}); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(out)
	flow := []row{}
	for dec.More() {
		var m row
		if err = dec.Decode(&m); err != nil {
			return nil, err
		}
		if _, ok := m["confirm"]; ok {
			answer := "no"
			if len(f.Answers) > 0 {
				answer = f.Answers[0]
				f.Answers = f.Answers[1:]
			}
			fmt.Fprintln(in, answer)
		}
		if s, ok := m["text"].(string); ok && len(flow) > 0 {
			last := flow[len(flow)-1]
			if prev, ok := last["text"].(string); ok {
				last["text"] = prev + s
				continue
			}
		}
		flow = append(flow, m)
	}
	return flow, nil
}
