package team

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
)

const testID = "abababab-123"
const prefix = ".ollacode-" + testID

func room(t *testing.T) (config.Home, string) {
	t.Helper()
	home := config.Home(t.TempDir())
	base, err := home.Storage(string(home), "teams")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, testID)
	for _, name := range workers {
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put(t, dir, "state.json", `{"status":"작업 중"}`)
	return home, dir
}

func put(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMailboxMatchesJS(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node unavailable")
	}
	const rows = "@codex API v2\r\n@codex API v2\n@all api_key=testvalue123\n@../ bad\n"
	const body = "전체\n공지\x1b[31m!\x1b[0m"
	const script = `
import {mailbox,post} from './src/mailbox.js';
import fs from 'node:fs';
import path from 'node:path';
const [home,dir,id,rows,body]=process.argv.slice(1);
const m=mailbox(dir,id,()=>{});
const file=(name,ext)=>path.join(dir,name,m.prefix+ext);
fs.writeFileSync(file('claude','.outbox'),rows);
const result=post(home,id,'all',body);
m.sync();m.close();
console.log(JSON.stringify([result,...m.history,...['claude','codex','antigravity'].map(w=>fs.readFileSync(file(w,'.inbox'),'utf8'))]));`
	h, d := room(t)
	cmd := exec.Command("node", "--input-type=module", "-e", script, string(h), d, testID, rows, body)
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "HOME="+string(h), "USERPROFILE="+string(h))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var want []string
	if err := json.Unmarshal(out, &want); err != nil {
		t.Fatal(err)
	}
	home, dir := room(t)
	put(t, dir, filepath.Join("claude", prefix+".outbox"), rows)
	result, err := Post(home, string(home), testID, "all", body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	history, err := RunMailbox(ctx, dir, testID, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	got := append([]string{result}, history...)
	for _, name := range workers {
		raw, err := os.ReadFile(filepath.Join(dir, name, prefix+".inbox"))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(raw))
	}
	if !reflect.DeepEqual(got, want) || strings.Contains(strings.Join(got, ""), "testvalue123") {
		t.Fatalf("Go %q JS %q", got, want)
	}
}

func TestInboxPreservesMessages(t *testing.T) {
	_, dir := room(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	dest := filepath.Join("codex", prefix+".inbox")
	for _, size := range []int{32767, 32768, 32769, inboxLimit, inboxLimit + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			m := mailbox{root: root, prefix: prefix, seen: map[string]bool{}, report: func(string) {}}
			want := strings.Repeat("x", size-1) + "\n"
			put(t, dir, dest, want)
			for _, body := range []string{"첫째", "둘째"} {
				err := m.deliver(body, "user", "codex", body)
				if size >= inboxLimit {
					if err == nil || len(m.history) != 0 || len(m.seen) != 0 {
						t.Fatal("oversized inbox accepted")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					want += "user → codex " + body + "\n"
				}
				got, err := root.ReadFile(dest)
				if err != nil || string(got) != want {
					t.Fatalf("got %d bytes, want %d: %v", len(got), len(want), err)
				}
			}
		})
	}
}

func TestMailLimitsAndRetry(t *testing.T) {
	home, dir := room(t)
	for _, bad := range [][3]string{{"../", "all", "msg"}, {testID, "../", "msg"}, {testID, "all", " "}} {
		if _, err := Post(home, string(home), bad[0], bad[1], bad[2]); err == nil {
			t.Fatal(bad)
		}
	}
	put(t, dir, "state.json", `{"status":"중단"}`)
	if _, err := Post(home, string(home), testID, "all", "x"); err == nil {
		t.Fatal("inactive team")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := mailbox{root: root, prefix: prefix, seen: map[string]bool{}, report: func(string) {}}
	dest := filepath.Join("codex", prefix+".inbox")
	if err := root.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.deliver("a", "user", "all", "hello"); err == nil {
		t.Fatal("expected delivery error")
	}
	if err := root.Remove(dest); err != nil {
		t.Fatal(err)
	}
	if err := m.deliver("a", "user", "all", "hello"); err != nil {
		t.Fatal(err)
	}
	b, err := root.ReadFile(filepath.Join("claude", prefix+".inbox"))
	if err != nil || strings.Count(string(b), "hello") != 1 {
		t.Fatal(string(b), err)
	}
	var rows strings.Builder
	for i := range 65 {
		fmt.Fprintf(&rows, "@codex %d\n", i)
	}
	put(t, dir, filepath.Join("claude", prefix+".outbox"), rows.String())
	for range 2 {
		if err := m.sync(); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.history) != 60 {
		t.Fatal(len(m.history))
	}
}
