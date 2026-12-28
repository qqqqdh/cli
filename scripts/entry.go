package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func entry(cli string) error {
	dir, err := os.MkdirTemp("", "ollacode-entry-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	type request struct {
		Model    string
		Messages []struct{ Role, Content string }
	}
	requests := make(chan request, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		var req request
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) == 0 {
			http.Error(w, "invalid request", 400)
			return
		}
		select {
		case requests <- req:
		default:
			http.Error(w, "extra request", 400)
			return
		}
		if req.Messages[len(req.Messages)-1].Role == "tool" {
			fmt.Fprintln(w, `{"message":{"content":"완료"},"done":true}`)
			return
		}
		fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"read_file","arguments":{"path":"hello.txt"}}}]},"done":true}`)
	}))
	defer srv.Close()
	home := filepath.Join(dir, ".ollacode")
	if err = os.Mkdir(home, 0700); err != nil {
		return err
	}
	cfg := fmt.Sprintf(`{"ollamaHost":%q,"model":"fixture","maxTurns":1}`, srv.URL)
	if err = os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("설치 확인"), 0600); err != nil {
		return err
	}
	run := func(input string, args ...string) (int, string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append([]string{"--no-mcp", "--file", "hello.txt"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+dir, "USERPROFILE="+dir)
		cmd.Stdin = strings.NewReader(input)
		out, e := cmd.Output()
		return cmd.ProcessState.ExitCode(), strings.TrimSpace(string(out)), e
	}
	code, out, err := run("파일 읽기", "--max-turns", "2")
	if err != nil || code != 0 || out != "완료" || len(requests) != 2 {
		return fmt.Errorf("entry pipe %d: %q %v", code, out, err)
	}
	a, b := <-requests, <-requests
	if a.Model != "fixture" || a.Messages[len(a.Messages)-1].Content != "파일 읽기" || !strings.Contains(b.Messages[len(b.Messages)-1].Content, "1\t설치 확인") {
		return fmt.Errorf("entry model, prompt or file mismatch")
	}
	if code, _, _ := run("", "-p", "읽기"); code != 2 || len(requests) != 1 {
		return fmt.Errorf("entry turn limit: %d", code)
	}
	fmt.Println("PASS Go entry: piped prompt, model, file, turn limit")
	return nil
}
