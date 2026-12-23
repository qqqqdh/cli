package main

import (
	"bytes"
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
)

func TestInputFlags(t *testing.T) {
	dir, home := t.TempDir(), config.Home(t.TempDir())
	for name, data := range map[string]string{"pic.png": "abc", "index.html": "<div>fixture</div>", "secret.js": "not for model"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var count atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			fmt.Fprint(w, `{"capabilities":["vision"]}`)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		want := count.Add(1) == 2
		if bytes.Contains(raw, []byte("index.html")) != want || bytes.Contains(raw, []byte("YWJj")) != want || bytes.Contains(raw, []byte("not for model")) {
			t.Error("incorrect scope", string(raw))
		}
		fmt.Fprintln(w, `{"message":{"content":"ok"},"done":true}`)
	}))
	defer s.Close()
	for i, extra := range [][]string{nil, {"--image", "pic.png", "--web-context"}, {"--image", "../pic.png"}, {"--chat"}} {
		args := append([]string{"--model", "test", "-p", "review"}, extra...)
		var out, diag bytes.Buffer
		code := run(t.Context(), home, dir, s.URL, args, &out, &diag)
		if i < 2 && (code != 0 || out.String() != "ok\n") || i >= 2 && code != 1 {
			t.Fatal(i, code, diag.String())
		}
	}
	if count.Load() != 2 {
		t.Fatal("unexpected request")
	}
}

func TestLocalContext(t *testing.T) {
	dir, home := t.TempDir(), config.Home(t.TempDir())
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("app.js", "// skip\nconst token = 'fixturevalue';\nfunction run(){\r\n  hello();\n}\n")
	put("index.html", "<!DOCTYPE html>\n<div>페이지</div>\n")
	put("style.css", "body { color: blue }\n")
	put("secret.js", "hidden")
	put(".x.css", "hidden")
	put("bundle.min.js", "hidden")
	put("big.js", strings.Repeat("s", 262145))
	put("binary.js", "hi\x00")
	host := "http://127.0.0.1:11434"
	root := os.Getenv("OLLACODE_TARGET")
	if root == "" {
		root = "../.."
	}
	for _, tc := range []struct {
		url, q string
		limit  int
	}{
		{host, "페이지 개선", 3000}, {"http://localhost:11434", "review", 480}, {"http://[::1]", "html", 900},
		{host, "review", 479}, {host, "hello", 3000}, {"http://127.0.0.1.example", "review", 3000},
	} {
		args, _ := json.Marshal([]any{dir, tc.url, tc.q, tc.limit})
		cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `
 import {webContext} from './src/webContext.js';
 const [dir,ollamaHost,q,n]=JSON.parse(process.argv[1]);
 console.log(JSON.stringify(webContext(dir,{provider:'ollama',ollamaHost},q,n)?.text??''));`, string(args))
		cmd.Dir = root
		cmd.Env = []string{"HOME=" + string(home), "USERPROFILE=" + string(home), "SystemRoot=" + os.Getenv("SystemRoot")}
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(raw))
		}
		var want string
		if err := json.Unmarshal(bytes.TrimSpace(raw), &want); err != nil {
			t.Fatal(err, string(raw))
		}
		got := webContext(home, dir, tc.url, tc.q, tc.limit)
		if got != want || strings.Contains(got, "fixturevalue") || strings.Contains(got, "hidden") {
			t.Fatalf("%v: Go %q JS %q", tc, got, want)
		}
		if tc.q == "페이지 개선" && !strings.Contains(got, "[REDACTED]") {
			t.Fatal("missing mask")
		}
	}
	if err := os.MkdirAll(home.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home.UserConfig(), []byte(`{"policies":{"ollama":{"sandboxFiles":["style.css"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	got := webContext(home, dir, host, "css", 900)
	if !strings.Contains(got, "style.css") || strings.Contains(got, "app.js") {
		t.Fatal(got)
	}
	for i := 0; i < 9; i++ {
		put(fmt.Sprintf("f%d.js", i), "let x=1")
	}
	if got := webContext(config.Home(t.TempDir()), dir, host, "review", 3000); got != "" {
		t.Fatal("too many files")
	}
}

func TestAttachmentFiles(t *testing.T) {
	dir, home := t.TempDir(), config.Home(t.TempDir())
	for _, name := range []string{"a.PNG", "b.jpg", ".hidden.png", "no.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	imgs, err := attachments(home, dir, []string{"b.jpg", "a.PNG"})
	if err != nil || len(imgs) != 2 || imgs[0].Name != "b.jpg" || imgs[1].Base64 != "YWJj" {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(dir, "a.PNG"), 20000001); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a.PNG", "../no.png", "no.txt", ".hidden.png", "missing.gif"} {
		if imgs, err := attachments(home, dir, []string{"b.jpg", bad}); err == nil || len(imgs) != 0 {
			t.Fatal(bad, err)
		}
	}
}
