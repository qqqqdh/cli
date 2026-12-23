package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestMentionParity(t *testing.T) {
	h, dir := config.Home(t.TempDir()), t.TempDir()
	for name, body := range map[string]string{"한 글.txt": "본문\r\nline", "pic.PNG": "abc", "folder/a": "alpha", "folder/sub/b": "bravo", "folder/sub.txt": "file", "bin": "x\x00y", "long": strings.Repeat("😀", 10001), "nested": "@folder/a"} {
		put(t, filepath.Join(dir, name), body)
	}
	root := os.Getenv("OLLACODE_TARGET")
	if root == "" {
		root = "../.."
	}
	for _, q := range []string{"user@folder/a @missing", "@\"한 글.txt\" @./folder/a @folder/a", "@pic.PNG @./pic.PNG @bin", "@folder @nested", "a\u3000@folder/a\n@long"} {
		cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `import {expandMentions} from './src/files.js'; import path from 'node:path';
 const {blocks,images}=expandMentions(process.argv[2],process.argv[1]);
 console.log(JSON.stringify([blocks,images.map(x=>path.basename(x))]));`, dir, q)
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + string(h), "USERPROFILE=" + string(h), "SystemRoot=" + os.Getenv("SystemRoot")}
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(raw))
		}
		var want [2][]string
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
		m := media{home: h, dir: dir, mentions: true}
		got, err := m.input(t.Context(), q)
		text := strings.Join(append([]string{q}, want[0]...), "\n\n")
		if err != nil || got.Text != text || len(got.Images) != len(want[1]) {
			t.Fatalf("mismatch %q, got %d chars vs %d, %v", q, len(got.Text), len(text), err)
		}
		for i, name := range want[1] {
			if got.Images[i].Name != name || got.Images[i].Base64 != "YWJj" {
				t.Fatal("image mismatch")
			}
		}
	}
}

func TestMentionPolicy(t *testing.T) {
	h, dir := config.Home(t.TempDir()), t.TempDir()
	for _, p := range []string{"a", "dir/b", "dir/.hidden", "dir/secret.key", "dir/other", "pic.png"} {
		put(t, filepath.Join(dir, p), "token=fixturevalue")
	}
	m := media{home: h, dir: dir, mentions: true}
	in, err := m.input(t.Context(), "@a @dir")
	if err != nil || !strings.Contains(in.Text, "[REDACTED]") || strings.Contains(in.Text, "fixturevalue") || strings.Contains(in.Text, "hidden") || strings.Contains(in.Text, "secret.key") {
		t.Fatal(in.Text, err)
	}
	put(t, h.UserConfig(), `{"policies":{"ollama":{"sandboxFiles":["dir","dir/b"]}}}`)
	in, err = m.input(t.Context(), "@dir")
	if err != nil || strings.Contains(in.Text, "other") || !strings.Contains(in.Text, "\nb\n") {
		t.Fatal(in.Text, err)
	}
	for _, q := range []string{"@a", "@dir @../escape", "@dir/.hidden", "@pic.png"} {
		if _, err := m.input(t.Context(), q); err == nil {
			t.Fatalf("allowed %q", q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.input(ctx, "@dir"); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestMentionFlag(t *testing.T) {
	h, dir := config.Home(t.TempDir()), t.TempDir()
	put(t, filepath.Join(dir, "a.txt"), "attached-data")
	put(t, filepath.Join(dir, "pic.png"), "abc")
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprintln(w, `{"capabilities":["vision"]}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		v, _ := jscompat.Parse(raw)
		want := calls.Add(1) == 2
		if bytes.Contains(raw, []byte("attached-data")) != want || bytes.Contains(raw, []byte("YWJj")) != want || len(v.Get("tools").Items()) != 0 {
			t.Error("incorrect attachment or tool access")
		}
		fmt.Fprintln(w, `{"done":true,"message":{"content":"ok"}}`)
	}))
	defer srv.Close()
	for i, flags := range [][]string{{}, {"--mentions"}, {"--mentions", "-p", "@../x"}, {"--clipboard"}} {
		args := append([]string{"--model", "test", "-p", "compare @a.txt @pic.png"}, flags...)
		code := run(t.Context(), h, dir, srv.URL, args, io.Discard, io.Discard)
		if (code == 0) != (i < 2) {
			t.Fatalf("case %d status %d", i, code)
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}
