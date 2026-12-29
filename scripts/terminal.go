package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type wheelFrame struct {
	Cols, Choice                                                                                         int
	Approval, Mode, Cleared, Older, Held, Latest, Scrolled, Restored, Edited, Previous, Panel, FinalMode string
}

func (f wheelFrame) check() error {
	if strings.Count(f.Approval, "run_shell") != 1 || f.Mode != "vt200" || f.Choice != 2 || strings.Contains(f.Cleared, "run_shell") || strings.Contains(f.Cleared, "require('fs')") {
		return errors.New("approval or mouse isolation")
	}
	line := func(s, n string) bool { return regexp.MustCompile("답변 줄 " + n + `\b`).MatchString(s) }
	if !line(f.Older, "64") || line(f.Older, "70") || f.Held != f.Older || !line(f.Latest, "71") || !line(f.Restored, "71") {
		return errors.New("live scrolling")
	}
	if !strings.Contains(f.Scrolled, "Ollacode") || !strings.Contains(f.Scrolled, "❯ abc") || strings.Contains(f.Scrolled, "PREVIOUS_REQUEST") || line(f.Scrolled, "71") || strings.Contains(f.Scrolled, "64;1;4M") {
		return errors.New("draft scrolling")
	}
	if f.Edited != "abXc" || f.Previous != "PREVIOUS_REQUEST" || !strings.Contains(f.Panel, "기록 3\n") || f.FinalMode != "none" {
		return errors.New("history, panel or mouse restore")
	}
	return nil
}

func terminalCheck(mode string, args []string) error {
	paths := []string{".", ".qa/ui-check"}
	if len(args) > len(paths) {
		return errors.New("expected [package root] [xterm installation]")
	}
	copy(paths, args)
	for i, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		paths[i] = abs
	}
	script, err := filepath.Abs("scripts/testdata/" + mode + ".mjs")
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "olla-terminal-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", script, paths[0], paths[1])
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return err
	}
	if mode == "wheel" {
		var frames []wheelFrame
		if err = json.Unmarshal(data, &frames); err != nil {
			return err
		}
		if len(frames) != 3 {
			return errors.New("missing wheel frames")
		}
		for i, w := range []int{60, 100, 156} {
			if frames[i].Cols != w {
				return fmt.Errorf("missing width %d", w)
			}
			if err = frames[i].check(); err != nil {
				return fmt.Errorf("%d columns: %w", w, err)
			}
		}
	} else {
		var r struct {
			Calls, ExitCode int
			Early           bool
			Before, After   string
		}
		if err = json.Unmarshal(data, &r); err != nil {
			return err
		}
		b, err := os.ReadFile(filepath.Join(home, "executions.txt"))
		if err != nil {
			return err
		}
		if r.ExitCode != 0 || r.Calls != 1 || r.Early || string(b) != "1" {
			return errors.New("expected exactly one approved execution")
		}
		if strings.Count(r.Before, "run_shell 실행할까요") != 1 || !strings.Contains(r.Before, "같은 명령만") || strings.Contains(r.After, "run_shell 실행할까요") || !regexp.MustCompile(`완료\s+run_shell`).MatchString(r.After) {
			return errors.New("incorrect approval screen")
		}
	}
	fmt.Println("PASS", mode)
	return nil
}
