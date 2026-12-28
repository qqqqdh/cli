package check

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	pty "github.com/aymanbagabas/go-pty"
	"github.com/charmbracelet/x/vt"
)

var mode = flag.String("replay", "", "full, load, paste or cli")
var save = flag.Bool("save", false, "save terminal report")
var widths = [][2]int{{60, 22}, {100, 30}, {156, 35}}
var long = strings.Repeat("가나다라마바사아자차\n", 1000) + "끝문장"
var progress = regexp.MustCompile("진행 ([0-9]{2})/50")

type frame struct {
	data []byte
	at   time.Time
}
type terminal struct {
	t                  *testing.T
	p                  pty.Pty
	vt                 *vt.Emulator
	frames             chan frame
	exit               chan error
	screen, trace, ack string
	raw                bytes.Buffer
	at                 time.Time
	cols               int
	closed             bool
	observe            func()
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func open(t *testing.T, dir string, w, h int, shell string) *terminal {
	t.Helper()
	p, err := pty.New()
	must(t, err)
	t.Cleanup(func() { p.Close() })
	must(t, p.Resize(w, h))
	exe := os.Getenv("OLLACODE_UI_EXE")
	if exe == "" {
		exe = "preview"
		if runtime.GOOS == "windows" {
			exe += ".exe"
		}
	}
	if *mode == "cli" {
		exe = "../bin/ollacode.exe"
	}
	exe, err = filepath.Abs(exe)
	must(t, err)
	r := &terminal{t: t, p: p, vt: vt.NewEmulator(w, h), cols: w, frames: make(chan frame, 128), exit: make(chan error, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	cmd := p.CommandContext(ctx, exe)
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	switch shell {
	case "cmd":
		script := "@echo off\r\necho BEFORE\r\n\"%OLLACODE_PREVIEW%\"\r\nif errorlevel 1 exit /b 1\r\necho AFTER\r\nping -n 2 127.0.0.1 >nul\r\n"
		must(t, os.WriteFile(filepath.Join(dir, "replay.cmd"), []byte(script), 0600))
		cmd = p.CommandContext(ctx, filepath.Join(system, "cmd.exe"), "/d", "/c", "replay.cmd")
	case "powershell":
		cmd = p.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-Command", "echo BEFORE; & $env:OLLACODE_PREVIEW; if ($LASTEXITCODE) {exit 1}; echo AFTER; Start-Sleep 1")
	}
	cmd.Dir = dir
	for _, s := range os.Environ() {
		key, _, _ := strings.Cut(s, "=")
		switch strings.ToUpper(key) {
		case "TERM", "FORCE_COLOR", "NO_COLOR", "CI", "OLLACODE_UI_TRACE", "OLLACODE_UI_ACK", "HOME", "USERPROFILE", "OLLACODE_PREVIEW":
			continue
		}
		cmd.Env = append(cmd.Env, s)
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "FORCE_COLOR=1", "HOME="+dir, "USERPROFILE="+dir, "OLLACODE_PREVIEW="+exe)
	if shell == "" && *mode != "cli" && *mode != "paste" {
		r.trace = filepath.Join(dir, "trace.jsonl")
		r.ack = filepath.Join(dir, "ack")
		cmd.Env = append(cmd.Env, "OLLACODE_UI_TRACE="+r.trace, "OLLACODE_UI_ACK="+r.ack)
	}
	must(t, cmd.Start())
	t.Cleanup(func() {
		if !r.closed {
			cmd.Process.Kill()
		}
		r.vt.Close()
	})
	go func() { r.exit <- cmd.Wait() }()
	go io.Copy(p, r.vt)
	go func() {
		defer close(r.frames)
		b := make([]byte, 65536)
		for {
			n, err := p.Read(b)
			if n > 0 {
				select {
				case r.frames <- frame{bytes.Clone(b[:n]), time.Now()}:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	if *mode == "cli" {
		r.wait("Ctrl+D", 45*time.Second)
		return r
	}
	r.wait("UI LAB", 45*time.Second)
	r.wait("대기 0", 15*time.Second)
	if runtime.GOOS == "windows" {
		r.settle(350 * time.Millisecond)
		if strings.Contains(r.screen, "❯ y▏") {
			r.send("\x15")
		}
	}
	r.wait("❯ ▏", 6*time.Second)
	return r
}

func (r *terminal) render(f frame) {
	r.at = f.at
	r.raw.Write(f.data)
	_, err := r.vt.Write(f.data)
	must(r.t, err)
	var lines []string
	pos := r.vt.CursorPosition()
	for y := 0; y < r.vt.Height(); y++ {
		var line strings.Builder
		for x := 0; x < r.vt.Width(); x++ {
			if !r.vt.CursorHidden() && pos.X == x && pos.Y == y {
				line.WriteString("▏")
			}
			c := r.vt.CellAt(x, y)
			if c == nil {
				line.WriteByte(' ')
			} else if c.Width > 0 {
				line.WriteString(c.Content)
			}
		}
		lines = append(lines, strings.TrimRight(line.String(), " "))
	}
	r.screen = strings.Join(lines, "\n")
	if r.observe != nil {
		r.observe()
	}
}

func (r *terminal) until(ok func(string) bool, d time.Duration) {
	r.t.Helper()
	timer := time.NewTimer(d)
	defer timer.Stop()
	for !ok(r.screen) {
		select {
		case f, open := <-r.frames:
			if !open {
				r.t.Fatalf("%d terminal closed\n%s", r.cols, r.screen)
			}
			r.render(f)
		case <-timer.C:
			r.t.Fatalf("%d timeout\n%s", r.cols, r.screen)
		}
	}
}
func (r *terminal) settle(d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case f, ok := <-r.frames:
			if !ok {
				return
			}
			r.render(f)
		case <-timer.C:
			return
		}
	}
}
func (r *terminal) wait(text string, d time.Duration) {
	r.t.Helper()
	r.until(func(s string) bool { return strings.Contains(s, text) }, d)
}
func (r *terminal) send(s string)   { r.t.Helper(); _, err := io.WriteString(r.p, s); must(r.t, err) }
func (r *terminal) resize(w, h int) { r.vt.Resize(w, h); must(r.t, r.p.Resize(w, h)) }
func (r *terminal) quit() {
	r.send("\x04")
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case f, ok := <-r.frames:
			if ok {
				r.render(f)
			} else {
				r.frames = nil
			}
		case err := <-r.exit:
			r.closed = true
			must(r.t, err)
			r.settle(150 * time.Millisecond)
			return
		case <-timer.C:
			r.t.Fatal("PTY exit timeout")
		}
	}
}

type event struct {
	Kind, Type, RunID, State string
	Step, Seq                int
	US                       int64
}

func (r *terminal) events() []event {
	b, err := os.ReadFile(r.trace)
	must(r.t, err)
	if !bytes.HasSuffix(b, []byte("\n")) {
		r.t.Fatal("incomplete trace")
	}
	var events []event
	for line := range bytes.Lines(b) {
		var e event
		must(r.t, json.Unmarshal(line, &e))
		events = append(events, e)
	}
	return events
}
func (r *terminal) ackStep(n int) { must(r.t, os.WriteFile(r.ack, []byte(strconv.Itoa(n)), 0600)) }
