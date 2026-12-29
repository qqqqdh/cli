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
	"slices"
	"strings"
	"time"
)

func chatTest(args []string) error {
	root := "."
	for _, a := range args {
		if a != "--inline" && a != "--escape" {
			root = a
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	script, err := filepath.Abs("scripts/testdata/chat.mjs")
	if err != nil {
		return err
	}
	home, err := os.MkdirTemp("", "olla-chat-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "node", append([]string{script, root}, args...)...)
	c.Dir = home
	c.Stderr = os.Stderr
	b, err := c.Output()
	if err != nil {
		return err
	}
	var r struct {
		ExitCode, N                               int
		Think                                     *bool
		Transcript, Top, Draft, Buf, First, Third string
	}
	if err = json.Unmarshal(b, &r); err != nil {
		return err
	}
	inline, escape := slices.Contains(args, "--inline"), slices.Contains(args, "--escape")
	if r.ExitCode != 0 || r.Think == nil || *r.Think || !strings.Contains(r.Transcript, "대화 기록") || !strings.Contains(r.Top, "어떤식으로 개편") || !strings.Contains(r.Draft, "초안 유지") {
		return errors.New("chat transcript or draft")
	}
	for _, f := range []string{"index.html", "style.css", "app.js"} {
		if !strings.Contains(r.First, f) {
			return fmt.Errorf("missing %s", f)
		}
	}
	if strings.Contains(r.First, "secret.js") || strings.Contains(r.Buf, "HIDDEN") || strings.Contains(r.Buf, "기록 저장 실패") {
		return errors.New("unexpected chat content")
	}
	if escape {
		if r.N != 2 || !strings.Contains(r.Buf, "/retry 재시도") {
			return errors.New("escape")
		}
	} else if r.N != 3 || !strings.Contains(r.Third, "즉시 요청") {
		return errors.New("queue")
	}
	switches := regexp.MustCompile("\x1b\\[\\?1049[hl]").FindAllString(r.Buf, -1)
	if inline {
		if len(switches) != 0 || strings.Contains(r.Buf, "\x1b[4;24r") {
			return errors.New("inline screen")
		}
	} else {
		if !slices.Equal(switches, []string{"\x1b[?1049h", "\x1b[?1049l"}) || strings.Index(r.Buf, "?1049h") >= strings.Index(r.Buf, "Ollacode") || strings.Index(r.Buf, "?1049l") <= strings.LastIndex(r.Buf, "초안 유지") {
			return errors.New("alternate screen")
		}
		if strings.Count(r.Buf, "Ollacode") != 1 || !regexp.MustCompile(`Ollacode.*v2\.\d+\.\d+.*일반.*매번 확인`).MatchString(r.Buf) || regexp.MustCompile(`\bask\b|MCP   \d+ 스킬|/start 시작 안내`).MatchString(r.Buf) {
			return errors.New("chat header")
		}
		for _, s := range []string{"\x1b[4;24r", "\x1b[r\x1b[?1049l", "\x1bD\x1bD\x1bD\x1b[3A"} {
			if !strings.Contains(r.Buf, s) {
				return errors.New("screen scroll region")
			}
		}
	}
	if strings.Count(r.Buf, "⎿ 중단됨") != 1 || !strings.Contains(r.Buf, "대기 1") || !strings.Contains(r.Buf, "Enter 다음 요청") {
		return errors.New("interrupt")
	}
	legacy, err := os.ReadFile(filepath.Join(home, ".ollacode", "history"))
	if err != nil || string(legacy) != "legacy" {
		return errors.New("legacy history changed")
	}
	dir := filepath.Join(home, ".ollacode", "input-history-v2")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) == 0 {
		return errors.New("missing input history")
	}
	data, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if err != nil || !strings.HasPrefix(string(data), "olla1.") {
		return errors.New("unencrypted history")
	}
	fmt.Println("PASS chat transcript, queue, interrupt, web context and encrypted history")
	return nil
}
