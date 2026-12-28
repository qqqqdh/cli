package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
)

func TestBackupFailureAndBusyService(t *testing.T) {
	h := config.Home(t.TempDir())
	cwd := t.TempDir()
	dir, err := h.Storage(cwd, "service")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(installDir(h), "backups"), "preserve")
	if _, err = backupUser(t.Context(), h); err == nil {
		t.Fatal("invalid backup destination accepted")
	}
	put(t, filepath.Join(dir, "pid"), strconv.Itoa(os.Getpid()))
	put(t, filepath.Join(dir, "12345678abcd.json"), `{"id":"12345678abcd","goal":"test","state":"진행","lines":[]}`)
	if _, err = pauseService(t.Context(), h, cwd); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "stop")); !os.IsNotExist(err) {
		t.Fatal("busy service interrupted")
	}
}

func TestInterruptedServiceRestart(t *testing.T) {
	h := config.Home(t.TempDir())
	cwd := t.TempDir()
	key, err := config.ProjectKey(cwd)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(installDir(h), "restart-service")
	put(t, marker, key)
	if _, err := pauseService(t.Context(), h, t.TempDir()); err == nil {
		t.Fatal("accepted different project")
	}
	if restart, err := pauseService(t.Context(), h, cwd); err != nil || !restart {
		t.Fatal("lost restart", err)
	}
}

func TestNativeInstall(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two native versions")
	}
	h := config.Home(t.TempDir())
	dir := installDir(h)
	live := filepath.Join(dir, binaryName())
	key := filepath.Join(string(h), "trusted.pem")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	put(t, key, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	read := func(path string) []byte {
		t.Helper()
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	sign := func(folder, v, platform string) {
		b, e := json.Marshal(map[string]string{"version": v, "os": platform, "arch": runtime.GOARCH, "sha256": digestBinary(read(filepath.Join(folder, binaryName())))})
		if e != nil {
			t.Fatal(e)
		}
		put(t, filepath.Join(folder, "manifest.json"), string(b))
		put(t, filepath.Join(folder, "manifest.sig"), base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b)))
	}
	build := func(v string) string {
		folder := t.TempDir()
		cmd := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X main.version="+v, "-o", filepath.Join(folder, binaryName()), ".")
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%s %v", out, e)
		}
		sign(folder, v, runtime.GOOS)
		return folder
	}
	a, b := build("3.0.0"), build("3.1.0")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", string(h))
	t.Setenv("USERPROFILE", string(h))
	session := filepath.Join(h.Sessions(), "keep.json")
	put(t, session, "session")
	update := func(ok bool, args ...string) error {
		t.Helper()
		_, e := standalone(ctx, h, string(h), append([]string{"update"}, args...), nil, io.Discard, io.Discard)
		if ok != (e == nil) {
			t.Fatalf("%s: %v", args, e)
		}
		return e
	}
	put(t, h.UserConfig(), `{"policies":{"ollama":{"shell":false}}}`)
	update(false, "install", a, key)
	put(t, h.UserConfig(), "{}")
	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, e := nativeUpdate(stopped, h, string(h), []string{"install", a, key}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("unexpected write")
	}
	pkg := t.TempDir()
	put(t, filepath.Join(pkg, "bin", "ollacode.js"), "")
	put(t, filepath.Join(pkg, "package.json"), "{}")
	update(false, "migrate", a, key, pkg)
	put(t, filepath.Join(pkg, "package.json"), `{"name":"ollama-agent-cli","version":"2.0.22"}`)
	update(true, "migrate", a, key, pkg)
	copies, e := filepath.Glob(filepath.Join(dir, "backups", "*", "complete"))
	if e != nil || len(copies) != 1 {
		t.Fatal("missing backup", e)
	}
	backup := filepath.Dir(copies[0])
	if string(read(filepath.Join(backup, "sessions", "keep.json"))) != "session" || string(read(filepath.Join(backup, "config.json"))) != "{}" {
		t.Fatal("incomplete backup")
	}
	update(false, "install", b, key)
	update(false, "upgrade", "--github")
	update(false, "upgrade", "--github", "../3.1.0")
	put(t, h.UserConfig(), `{"policies":{"ollama":{"network":false}}}`)
	if err := update(false, "upgrade", "--github", "3.0.0"); !strings.Contains(err.Error(), "권한") {
		t.Fatal(err)
	}
	put(t, h.UserConfig(), "{}")
	update(false, "rollback")
	cmd := exec.CommandContext(ctx, live, "study")
	cmd.Dir = string(h)
	in, e := cmd.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer in.Close()
	if _, e = bufio.NewReader(out).ReadString('\n'); e != nil {
		t.Fatal(e)
	}
	if e = update(false, "upgrade", b); !errors.Is(e, errBusy) {
		t.Fatal(e)
	}
	in.Close()
	cmd.Wait()
	put(t, filepath.Join(b, "manifest.sig"), "invalid")
	update(false, "upgrade", b)
	sign(b, "3.1.0", "wrong")
	update(false, "upgrade", b)
	sign(b, "3.2.0", runtime.GOOS)
	update(false, "upgrade", b)
	if e = probeNative(ctx, live, "3.0.0"); e != nil {
		t.Fatal(e)
	}
	sign(b, "3.1.0", runtime.GOOS)
	selfUpdate := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, live, append([]string{"update"}, args...)...)
		cmd.Dir = string(h)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("installed %v: %s %v", args, out, err)
		}
	}
	selfUpdate("upgrade", b)
	update(false, "upgrade", a)
	s, e := loadInstall(dir)
	if e != nil {
		t.Fatal(e)
	}
	s.Pending = s.Previous
	if e = s.save(dir); e != nil {
		t.Fatal(e)
	}
	if e = atomicfile.Write(live, read(filepath.Join(a, binaryName())), 0700); e != nil {
		t.Fatal(e)
	}
	update(false, "native-status")
	update(true, "recover")
	if e = probeNative(ctx, live, "3.1.0"); e != nil {
		t.Fatal(e)
	}
	selfUpdate("rollback")
	if e = probeNative(ctx, live, "3.0.0"); e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(dir, s.Active.Digest+".bin"), "bad")
	update(false, "rollback")
	update(true, "native-status")
	if string(read(h.UserConfig())) != "{}" || string(read(session)) != "session" {
		t.Fatal("user data changed")
	}
	if output, e := exec.CommandContext(ctx, live, "collab").CombinedOutput(); e != nil || !strings.Contains(string(output), strings.TrimSpace(collaborationHelp)) {
		t.Fatalf("%s %v", output, e)
	}
}
