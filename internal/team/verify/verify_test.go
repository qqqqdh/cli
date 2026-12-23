package verify

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, dir, file, body string) {
	t.Helper()
	path := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func nodePath(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	return path
}

func TestNodeAndRepair(t *testing.T) {
	dir := t.TempDir()
	check := Node(nodePath(t))
	write(t, dir, "one.test.cjs", "require('node:assert/strict').equal(require('./value.cjs'),2);console.log('ok')")
	write(t, dir, "value.cjs", "module.exports=1")
	got, err := Loop(t.Context(), dir, "one.test.cjs", check, func(ctx context.Context, log string, n int) error {
		if n != 1 || !strings.Contains(log, "AssertionError") {
			t.Fatal(n, log)
		}
		write(t, dir, "value.cjs", "module.exports=2")
		return nil
	})
	if err != nil || !got.OK || got.Repairs != 1 || got.Log != "ok\n" {
		t.Fatal(got, err)
	}
}

func TestRepairGuards(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "check.js", "original")
	calls := 0
	fail := func(context.Context, string, string) (Result, error) { calls++; return Result{Log: "failed"}, nil }
	got, err := Loop(t.Context(), dir, "check.js", fail, func(context.Context, string, int) error { return nil })
	if err != nil || got.OK || got.Repairs != 2 || calls != 3 {
		t.Fatal(got, calls, err)
	}
	_, err = Loop(t.Context(), dir, "check.js", fail, func(context.Context, string, int) error {
		write(t, dir, "check.js", "modified")
		return nil
	})
	if err == nil || err.Error() != "검증 파일 변경 감지" || calls != 4 {
		t.Fatal(err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, err = Loop(ctx, dir, "check.js", fail, func(context.Context, string, int) error { cancel(); return nil })
	if !errors.Is(err, context.Canceled) || calls != 5 {
		t.Fatal(err, calls)
	}
}

func TestNodeRestrictions(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "test project")
	write(t, base, "outside.js", "console.log('outside')")
	write(t, dir, ".private/test.js", "")
	write(t, dir, "test.txt", "")
	write(t, dir, "check.mjs", `
 import fs from 'node:fs'
 import assert from 'node:assert/strict'
 assert.equal(process.env.QA_PROBE_KEY,undefined)
 assert.throws(()=>fs.readFileSync('../outside.js'),{code:'ERR_ACCESS_DENIED'})
 assert.throws(()=>fs.writeFileSync('no','no'),{code:'ERR_ACCESS_DENIED'})
 console.error('not in log')
 console.log('safe')
 `)
	t.Setenv("QA_PROBE_KEY", "test-value")
	t.Setenv("NODE_OPTIONS", "--not-a-real-option")
	check := Node(nodePath(t))
	for _, file := range []string{"../outside.js", filepath.Join(base, "outside.js"), ".private/test.js", "test.txt", "missing.js"} {
		if _, err := check(t.Context(), dir, file); err == nil {
			t.Fatal(file)
		}
	}
	if err := os.Link(filepath.Join(base, "outside.js"), filepath.Join(dir, "linked.js")); err == nil {
		if _, err := check(t.Context(), dir, "linked.js"); err == nil {
			t.Fatal("accepted hardlink")
		}
	}
	if _, err := Node("")(t.Context(), dir, "check.mjs"); err == nil || !strings.Contains(err.Error(), "Node.js") {
		t.Fatal(err)
	}
	got, err := check(t.Context(), dir, "check.mjs")
	if err != nil || !got.OK || got.Log != "safe\n" {
		t.Fatal(got, err)
	}
}

func TestNodeLimitsAndStop(t *testing.T) {
	dir := t.TempDir()
	check := Node(nodePath(t))
	write(t, dir, "check.js", "process.stderr.write('x'.repeat(512001));setInterval(()=>{},1000)")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := check(ctx, dir, "check.js"); !errors.Is(err, errOutput) {
		t.Fatal(err)
	}
	write(t, dir, "check.js", "setInterval(()=>{},1000)")
	short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	if _, err := check(short, dir, "check.js"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	write(t, dir, "check.js", "process.exit(2)")
	if _, err := check(t.Context(), dir, "check.js"); err == nil {
		t.Fatal("infrastructure failure treated as test result")
	}
}
