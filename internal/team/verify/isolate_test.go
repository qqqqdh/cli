package verify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/proc"
)

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("QA_PROBE_KEY", "not-forwarded")
	for _, name := range []string{"tests/테스트 1.cjs", "data/value.txt", ".env", ".hidden/check.js", "docs/test.pem", "folder/a.P12", "node_modules/example/index.js", "nested/credentials.json", "secret/token", "id_rsa.pub", "removed.js"} {
		write(t, dir, name, "fixture")
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-f", "--", "."}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = environment("PATH", "SystemRoot", "HOME", "USERPROFILE")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	if err := os.Remove(filepath.Join(dir, "removed.js")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "data/value.txt", "current")
	write(t, dir, "other.js", "not tracked")
	return dir
}

const testFile = "tests/테스트 1.cjs"

func TestSnapshot(t *testing.T) {
	dir := fixture(t)
	var snapshotDir string
	got, err := isolated(t.Context(), dir, testFile, func(ctx context.Context, s proc.StreamSpec, timeout time.Duration, limit int) (output, error) {
		if s.Name != "docker" || s.Args[0] != "run" || timeout != time.Minute || limit != 1<<20 {
			t.Fatal(s.Name, s.Args, timeout, limit)
		}
		if strings.Contains(strings.Join(s.Env, "\n"), "QA_PROBE_KEY=") {
			t.Fatal("env leak")
		}
		mount := s.Args[slices.Index(s.Args, "--mount")+1]
		snapshotDir = strings.TrimSuffix(strings.TrimPrefix(mount, "type=bind,src="), ",dst=/project,readonly")
		if snapshotDir == dir || snapshotDir == "" {
			t.Fatal("unsafe mount")
		}
		var files []string
		err := filepath.WalkDir(snapshotDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(snapshotDir, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil || !slices.Equal(files, []string{"data/value.txt", testFile}) {
			t.Fatal(files, err)
		}
		if b, err := os.ReadFile(filepath.Join(snapshotDir, "data", "value.txt")); err != nil || string(b) != "current" {
			t.Fatal(err, string(b))
		}
		return output{stdout: "\x1b[31mtoken=example123\x1b[0m", stderr: "hidden"}, nil
	})
	if err != nil || !got.OK || got.Log != "token=[REDACTED]" {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(snapshotDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("snapshot retained", err)
	}
}

func TestRejectedInput(t *testing.T) {
	dir := fixture(t)
	forbidden := func(context.Context, proc.StreamSpec, time.Duration, int) (output, error) {
		t.Fatal("Docker ran for rejected input")
		return output{}, nil
	}
	for _, file := range []string{"other.js", "removed.js", "data/value.txt", "../outside.js", ".hidden/check.js", "node_modules/example/index.js"} {
		if _, err := isolated(t.Context(), dir, file, forbidden); err == nil {
			t.Error(file)
		}
	}
	if _, err := dockerArgs("tmp,dir", "x.js", "name"); err == nil {
		t.Fatal("comma accepted")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := copyTracked(t.Context(), root, t.TempDir(), "data/value.txt", 6); !errors.Is(err, errSize) {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(dir, "data/value.txt"), filepath.Join(dir, "alias")); err == nil {
		if _, err := isolated(t.Context(), dir, testFile, forbidden); err == nil {
			t.Error("tracked hardlink accepted")
		}
	}
}

func TestDockerOutcomes(t *testing.T) {
	dir := fixture(t)
	for _, tc := range []struct {
		code    int
		err     error
		cleanup bool
	}{
		{1, nil, false}, {125, nil, false}, {-1, os.ErrNotExist, false}, {-1, errOutput, true}, {-1, context.DeadlineExceeded, true}, {-1, context.Canceled, true},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		var name string
		got, err := isolated(ctx, dir, testFile, func(ctx context.Context, s proc.StreamSpec, timeout time.Duration, limit int) (output, error) {
			calls++
			if calls == 1 {
				name = s.Args[3]
				if tc.err == context.Canceled {
					cancel()
				}
				return output{code: tc.code, stdout: "out", stderr: "password=example123"}, tc.err
			}
			if ctx.Err() != nil || timeout != 5*time.Second || !slices.Equal(s.Args, []string{"rm", "-f", name}) {
				t.Fatal("bad cleanup", s.Args)
			}
			return output{}, nil
		})
		cancel()
		if calls != 1 && !tc.cleanup || calls != 2 && tc.cleanup {
			t.Fatalf("calls %d for %+v", calls, tc)
		}
		switch {
		case tc.code == 1:
			if err != nil || got.OK || got.Log != "out\npassword=[REDACTED]" {
				t.Fatal(got, err)
			}
		case tc.err == context.Canceled:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		default:
			if err == nil || !strings.Contains(err.Error(), "호스트에서 대신 실행하지 않습니다") {
				t.Fatal(got, err)
			}
		}
	}
}

// The normal suite never starts containers. Enable on a local engine
// with the pinned image already present.
func TestDockerLive(t *testing.T) {
	if os.Getenv("OLLACODE_TEST_DOCKER") != "1" {
		t.Skip("set OLLACODE_TEST_DOCKER=1 to run the local container test")
	}
	dir := fixture(t)
	write(t, dir, testFile, `
 const fs=require('node:fs'),assert=require('node:assert/strict')
 assert.equal(process.getuid(),65534)
 assert.equal(process.env.QA_PROBE_KEY,undefined)
 assert.equal(process.cwd(),'/project')
 assert.throws(()=>fs.writeFileSync('new-file','blocked'))
 assert.ok(Object.values(require('node:os').networkInterfaces()).flat().every(n=>n.internal))
 for(const name of ['.git','.env','other.js','docs/test.pem','nested/credentials.json','node_modules'])assert.equal(fs.existsSync(name),false)
 if(fs.readFileSync('data/value.txt','utf8')!=='repaired'){
 console.error('token=fixture123'); process.exit(1)
 }
 console.log('isolated')
 `)
	got, err := Loop(t.Context(), dir, testFile, Isolated, func(ctx context.Context, log string, n int) error {
		if n != 1 || !strings.Contains(log, "token=[REDACTED]") || strings.Contains(log, "fixture123") {
			t.Fatal(n, log)
		}
		write(t, dir, "data/value.txt", "repaired")
		return nil
	})
	if err != nil || !got.OK || got.Repairs != 1 || got.Log != "isolated\n" {
		t.Fatal(got, err)
	}
	// Wait for this specific container to start, then cancel the CLI. The
	// Docker daemon should retain neither the container nor the mount.
	write(t, dir, testFile, "setInterval(()=>{},1000)")
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	started := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		_, err := isolated(ctx, dir, testFile, func(ctx context.Context, s proc.StreamSpec, timeout time.Duration, limit int) (output, error) {
			if s.Args[0] == "run" {
				started <- s.Args[3]
			}
			return run(ctx, s, timeout, limit)
		})
		done <- err
	}()
	var name string
	select {
	case name = <-started:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	query := func(ctx context.Context, all bool) bool {
		args := []string{"ps", "-q", "--filter", "name=^/" + name + "$"}
		if all {
			args = append(args, "-a")
		}
		out, err := exec.CommandContext(ctx, "docker", args...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return len(out) > 0
	}
	for !query(ctx, false) {
		select {
		case err := <-done:
			t.Fatal("container stopped early", err)
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if query(t.Context(), true) {
		t.Fatal("container retained", name)
	}
}

func TestCompareJavaScript(t *testing.T) {
	node := nodePath(t)
	dir := t.TempDir()
	write(t, dir, "ok.cjs", "process.stderr.write('ignore');console.log('a'.repeat(3010)+'한글')")
	write(t, dir, "fail.js", "console.log('failure');console.error('password=example123');process.exitCode=1")
	cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", `
 import {dockerArgs} from './src/isolate.js'
 import {checkFile} from './src/verify.js'
 const [dir,file]=process.argv.slice(1)
 const check=name=>checkFile(dir,name,new AbortController().signal)
 console.log(JSON.stringify({args:dockerArgs(dir,file,'example'),pass:await check('ok.cjs'),fail:await check('fail.js')}))
 `, dir, testFile)
	cmd.Dir = filepath.Join("..", "..", "..")
	cmd.Env = append(environment("PATH", "SystemRoot"), "HOME="+dir, "USERPROFILE="+dir)
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(string(raw), err)
	}
	var want struct {
		Args       []string
		Pass, Fail Result
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	args, err := dockerArgs(dir, testFile, "example")
	if err != nil || !slices.Equal(args, want.Args) {
		t.Fatal(args, want.Args, err)
	}
	for file, expected := range map[string]Result{"ok.cjs": want.Pass, "fail.js": want.Fail} {
		got, err := Node(node)(t.Context(), dir, file)
		if err != nil || got != expected {
			t.Fatal(file, err, got, expected)
		}
	}
}
