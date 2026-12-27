package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestPreviewVisionConfig(t *testing.T) {
	dir, home := t.TempDir(), config.Home(t.TempDir())
	put(t, home.UserConfig(), `{"visionModel":"eyes"}`)
	put(t, config.ProjectConfig(dir), `{"visionModel":"untrusted"}`)
	put(t, filepath.Join(dir, "sample.png"), "fixture")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, `{"models":[{"name":"remote","remote_host":"external"},{"name":"eyes:latest"}]}`)
		case "/api/show":
			fmt.Fprint(w, `{"capabilities":["completion"]}`)
		case "/api/chat":
			b, _ := io.ReadAll(r.Body)
			v, err := jscompat.Parse(b)
			if err != nil {
				t.Error(err)
				return
			}
			switch v.Get("model").Text() {
			case "eyes:latest", "override":
				fmt.Fprint(w, `{"done":true,"message":{"content":"seen"}}`)
			case "text":
				if !strings.Contains(string(b), "seen") {
					t.Error("missing description")
				}
				fmt.Fprintln(w, `{"done":true,"message":{"content":"ok"}}`)
			default:
				t.Error("unexpected model")
			}
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer server.Close()
	args := []string{"--model", "text", "--image", "sample.png", "-p", "describe"}
	var diag bytes.Buffer
	if run(t.Context(), home, dir, server.URL, args, io.Discard, &diag) != 0 {
		t.Fatal(diag.String())
	}
	put(t, home.UserConfig(), `{"visionModel":"remote"}`)
	if run(t.Context(), home, dir, server.URL, args, io.Discard, &diag) == 0 || !strings.Contains(diag.String(), "visionModel") {
		t.Fatal(diag.String())
	}
	if run(t.Context(), home, dir, server.URL, append(args, "--vision-model", "override"), io.Discard, &diag) != 0 {
		t.Fatal(diag.String())
	}
}

func TestPreview(t *testing.T) {
	dir := t.TempDir()
	home := config.Home(t.TempDir())
	for name, data := range map[string]string{"a.txt": "first\nsecond", "b.txt": "not-for-model"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		v, err := jscompat.Parse(raw)
		if err != nil || r.URL.Path != "/api/chat" || v.Get("model").Text() != "test" || !v.Get("stream").Truthy() || len(v.Get("tools").Items()) != 1 {
			t.Error("invalid request")
			return
		}
		if bytes.Contains(raw, []byte("not-for-model")) {
			t.Error("unauthorized file read")
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"read_file","arguments":{"path":"a.txt","offset":"2","limit":"1"}}}]}}`)
			fmt.Fprintln(w, `{"done":true,"message":{"tool_calls":[{"function":{"name":"read_file","arguments":{"path":"b.txt"}}},{"function":{"name":"read_file","arguments":{"path":"a.txt","PATH":"b.txt"}}},{"function":{"name":"write_file","arguments":{"path":"a.txt","content":""}}}]}}`)
		case 2:
			msgs := v.Get("messages").Items()
			if len(msgs) != 7 || msgs[3].Get("content").Text() != "    2\tsecond" {
				t.Error("wrong history", string(raw))
				return
			}
			for _, m := range msgs[4:] {
				if !strings.HasPrefix(m.Get("content").Text(), "ERROR:") {
					t.Error("unexpected tool success")
				}
			}
			fmt.Fprintln(w, `{"message":{"content":"완"}}`)
			fmt.Fprintln(w, `{"message":{"content":"료"},"done":true}`)
		default:
			t.Error("extra round")
		}
	}))
	defer server.Close()
	var out, diag bytes.Buffer
	code := run(t.Context(), home, dir, server.URL, []string{"--model", "test", "--file", "a.txt", "-p", "read"}, &out, &diag)
	if code != 0 || out.String() != "완료\n" || calls.Load() != 2 {
		t.Fatal(code, out.String(), diag.String())
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(data) != "first\nsecond" {
		t.Fatal("file changed", err)
	}
}

func TestMissingFileHint(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	args := jscompat.NewObject()
	_ = args.Set("path", "missing")
	result := reader(home, dir, "missing")(t.Context(), "read_file", args)
	if !result.Failed || !strings.Contains(result.Text, "ENOENT") || !strings.Contains(result.Text, "--file") {
		t.Fatal(result)
	}
}

func TestPolicyAndBudget(t *testing.T) {
	home := config.Home(t.TempDir())
	dir := t.TempDir()
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		fmt.Fprintln(w, `{"done":true,"message":{"tool_calls":[{"function":{"name":"run_shell","arguments":{}}}]}}`)
	}))
	defer s.Close()
	if err := os.MkdirAll(home.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		policy, file string
		want         int
	}{
		{`{"model":false}`, "", 1}, {`{"read":false}`, "a", 1}, {`{"sandboxFiles":["b"]}`, "a", 1}, {`{}`, ".env", 1}, {`{}`, "../outside", 1}, {`{}`, "", 2},
	} {
		if err := os.WriteFile(home.UserConfig(), []byte(`{"policies":{"ollama":`+tc.policy+`}}`), 0600); err != nil {
			t.Fatal(err)
		}
		var diag bytes.Buffer
		got := run(t.Context(), home, dir, s.URL, []string{"--model", "test", "--max-turns", "1", "--file", tc.file, "-p", "ask"}, io.Discard, &diag)
		if got != tc.want || got == 2 && !strings.Contains(diag.String(), "한도") {
			t.Fatal(tc, got, diag.String())
		}
	}
	if n.Load() != 1 {
		t.Fatal("expected only one allowed model request", n.Load())
	}
}
