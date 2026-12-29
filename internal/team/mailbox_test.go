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
	const lineBytes = len("user → codex 첫째\n")
	for _, size := range []int{
		32767, 32768, 32769,
		inboxLimit - lineBytes, inboxLimit - lineBytes + 1,
		inboxLimit - 1, inboxLimit, inboxLimit + 1,
	} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			m := mailbox{root: root, prefix: prefix, seen: map[string]bool{}, report: func(string) {}}
			want := strings.Repeat("x", size-1) + "\n"
			put(t, dir, dest, want)
			delivered := 0
			for _, body := range []string{"첫째", "둘째"} {
				line := "user → codex " + body + "\n"
				err := m.deliver(body, "user", "codex", body)
				if len(want)+len(line) > inboxLimit {
					if err == nil {
						t.Fatal("oversized delivery accepted")
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					delivered++
					want += line
				}
				if len(m.history) != delivered || len(m.seen) != 2*delivered {
					t.Fatalf("delivered=%d history=%v seen=%v", delivered, m.history, m.seen)
				}
				got, err := root.ReadFile(dest)
				if err != nil || string(got) != want {
					t.Fatalf("got %d bytes, want %d: %v", len(got), len(want), err)
				}
			}
		})
	}
}

func TestInboxFinalDrainPreservesUnsafeDestination(t *testing.T) {
	for _, kind := range []string{"full", "directory", "hardlink", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			home, dir := room(t)
			dest := filepath.Join(dir, "codex", prefix+".inbox")
			original := dest
			want := "keep\n"
			switch kind {
			case "full":
				want = strings.Repeat("x", inboxLimit)
			case "directory":
				if err := os.Mkdir(dest, 0700); err != nil {
					t.Fatal(err)
				}
				original = filepath.Join(dest, "keep")
			case "hardlink", "symlink":
				original = filepath.Join(dir, "codex", "keep")
			}
			if err := os.WriteFile(original, []byte(want), 0600); err != nil {
				t.Fatal(err)
			}
			if kind == "hardlink" {
				if err := os.Link(original, dest); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "symlink" {
				if err := os.Symlink("keep", dest); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			before, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Post(home, string(home), testID, "codex", "pending"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var m mailbox
			history, err := m.run(ctx, dir, testID, func(s string) { t.Error(s) })
			if err == nil || len(history) != 0 || len(m.seen) != 0 {
				t.Fatalf("history=%v seen=%v err=%v", history, m.seen, err)
			}
			after, err := os.Lstat(dest)
			if err != nil || !os.SameFile(before, after) {
				t.Fatalf("destination replaced: %v", err)
			}
			if got, err := os.ReadFile(original); err != nil || string(got) != want {
				t.Fatalf("original changed: got %d bytes, err=%v", len(got), err)
			}
		})
	}
}

func TestPartialBroadcastReservesOneSlotPerKey(t *testing.T) {
	_, dir := room(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m := mailbox{root: root, prefix: prefix, report: func(string) {}, history: make([]string, 58),
		seen: map[string]bool{"partial\x00claude": true, "partial\x00codex": true}}
	for _, key := range []string{"allowed", "over-limit", "partial", "over-limit"} {
		to := "antigravity"
		if key == "partial" {
			to = "all"
		}
		if err := m.deliver(key, "user", to, key); err != nil {
			t.Fatal(err)
		}
	}
	got, err := root.ReadFile(filepath.Join("antigravity", prefix+".inbox"))
	if err != nil || string(got) != "user → antigravity allowed\nuser → all partial\n" ||
		len(m.history) != 60 || m.seen["over-limit"] {
		t.Fatalf("got %q, messages=%d: %v", got, len(m.history), err)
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
