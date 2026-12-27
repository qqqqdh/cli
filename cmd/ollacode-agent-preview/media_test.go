package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
)

func fixtureMedia(t *testing.T) *media {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return &media{home: config.Home(t.TempDir()), dir: t.TempDir(), mentions: true, clipboard: func(context.Context) ([]byte, error) { return buf.Bytes(), nil }}
}

func TestStagedImages(t *testing.T) {
	s := fixtureMedia(t)
	put(t, filepath.Join(s.dir, "두 번째.png"), "abc")
	m := &chat{ctx: t.Context(), media: s}
	m.ask = func(turn *agent.Turn, _ func(string, string)) (string, error) {
		in, err := s.input(turn.Context, turn.Text)
		if err != nil {
			return "", err
		}
		if turn.Text == "first" {
			if len(in.Images) != 2 || in.Images[0].Name != "두 번째.png" || in.Images[1].Name != "clipboard.png" {
				t.Fatal("wrong order")
			}
		} else if len(in.Images) != 0 {
			t.Fatal("image carried over")
		}
		return "", nil
	}
	if enter(m, "/image @\"두 번째.png\"") != nil || m.current != nil {
		t.Fatal(m.note)
	}
	cmd := enter(m, "/image")
	if cmd == nil {
		t.Fatal(m.note)
	}
	m.Update(cmd())
	enter(m, "/attachments")
	if !strings.Contains(m.note, "clipboard.png") || !strings.Contains(m.note, "두 번째.png") {
		t.Fatal(m.note)
	}
	first := enter(m, "first")
	if first == nil {
		t.Fatal(m.note)
	}
	enter(m, "next")
	_, next := m.Update(first())
	if next == nil {
		t.Fatal(m.note)
	}
	m.Update(next())
}

func TestClipboardControls(t *testing.T) {
	s := fixtureMedia(t)
	m := &chat{ctx: t.Context(), media: s}
	cmd := enter(m, "/image")
	if cmd == nil {
		t.Fatal(m.note)
	}
	late := cmd()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(late)
	if len(s.staged) != 0 {
		t.Fatal("late clipboard")
	}
	cmd = enter(m, "/image")
	m.Update(cmd())
	if len(s.staged) != 1 {
		t.Fatal(m.note)
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if len(s.staged) != 0 {
		t.Fatal("not cleared")
	}
	put(t, s.home.UserConfig(), `{"policies":{"ollama":{"read":false}}}`)
	if enter(m, "/image") != nil {
		t.Fatal("read clipboard despite policy")
	}
}

func TestClipboardPolicyChange(t *testing.T) {
	s := fixtureMedia(t)
	m := &chat{ctx: t.Context(), media: s}
	m.Update(enter(m, "/image")())
	put(t, s.home.UserConfig(), `{"policies":{"ollama":{"sandboxFiles":[]}}}`)
	if enter(m, "send") == nil {
		t.Fatal(m.note)
	}
	if _, err := s.input(m.ctx, "send"); err == nil {
		t.Fatal("sandbox bypass")
	}
}

func TestClipboardInvalid(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("not png"), make([]byte, 20_000_001)} {
		s := fixtureMedia(t)
		s.clipboard = func(context.Context) ([]byte, error) { return b, nil }
		m := &chat{ctx: t.Context(), media: s}
		m.Update(enter(m, "/image")())
		if len(s.staged) != 0 || m.note == "" {
			t.Fatal("invalid image")
		}
	}
}

func TestDraftImages(t *testing.T) {
	m := &chat{ctx: t.Context(), media: fixtureMedia(t)}
	pasted := "🖼 로그\n" + strings.Repeat("로그\n", 80) + "@앞.png @\"자료/두 번째.png\" 질문 @끝.png"
	m.Update(tea.PasteMsg{Content: pasted})
	menu := tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}
	m.Update(menu)
	if !strings.Contains(m.View().Content, "두 번째.png") {
		t.Fatal("missing quoted image")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if string(m.draft) != pasted {
		t.Fatal("lost text")
	}
	m.Update(menu)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	want := strings.Replace(pasted, "@\"자료/두 번째.png\"", "", 1)
	if string(m.draft) != want || m.cursor != len([]rune(want)) || m.current != nil {
		t.Fatal("damaged draft")
	}
}

func TestLocalMentionVision(t *testing.T) {
	if os.Getenv("OLLACODE_TEST_VISION") != "1" {
		t.Skip("requires local llama3.1:8b and qwen3-vl:4b-instruct or OLLACODE_TEST_VISION_MODEL")
	}
	h, dir := config.Home(t.TempDir()), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	square := image.NewRGBA(image.Rect(0, 0, 128, 128))
	draw.Draw(square, square.Bounds(), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var b, out, diag bytes.Buffer
	if err := png.Encode(&b, square); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "square.png"), b.String())
	put(t, filepath.Join(dir, "number.txt"), "4827")
	args := []string{"--model", "llama3.1:8b", "--mentions", "-p", "Reply with only the English color of the solid square in @square.png and the exact number from @number.txt"}
	if model := os.Getenv("OLLACODE_TEST_VISION_MODEL"); model != "" {
		put(t, h.UserConfig(), fmt.Sprintf(`{"visionModel":%q}`, model))
	} else {
		args = append(args, "--vision-model", "qwen3-vl:4b-instruct")
	}
	code := run(ctx, h, dir, "http://127.0.0.1:11434", args, &out, &diag)
	if code != 0 || !strings.Contains(strings.ToLower(out.String()), "red") || !strings.Contains(out.String(), "4827") {
		t.Fatalf("want red and fixture number, status %d, %s", code, diag.String())
	}
}

func TestMentionBounds(t *testing.T) {
	h, dir := config.Home(t.TempDir()), t.TempDir()
	m := media{home: h, dir: dir, mentions: true}
	put(t, filepath.Join(dir, "large"), strings.Repeat("x", 2_000_001))
	put(t, filepath.Join(dir, "invalid"), "\xff")
	q := "@large @invalid"
	if in, err := m.input(t.Context(), q); err != nil || in.Text != q {
		t.Fatal("unexpected binary or oversized content", err)
	}
	for _, name := range []string{"one", "two", "three"} {
		put(t, filepath.Join(dir, name), strings.Repeat("a", 20000))
	}
	for _, text := range []string{"@one @two @three", strings.Repeat("@one ", 2) + "@two @three"} {
		if _, err := m.input(t.Context(), text); err == nil {
			t.Fatal("aggregate limit")
		}
	}
	var refs []string
	for i := 0; i < 9; i++ {
		name := fmt.Sprintf("f%d.png", i)
		put(t, filepath.Join(dir, name), "fixture")
		refs = append(refs, "@"+name)
	}
	if _, err := m.input(t.Context(), strings.Join(refs, " ")); err == nil {
		t.Fatal("image budget")
	}
}

func TestClipboardRequestIsolation(t *testing.T) {
	s := fixtureMedia(t)
	m := savedChat(t, s.home, s.dir)
	m.media = s
	m.Update(enter(m, "/image")())
	if enter(m, "/recover 1") != nil || !strings.Contains(m.note, "Ctrl+G") {
		t.Fatal("cross-session attachment")
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if enter(m, "my request") == nil {
		t.Fatal(m.note)
	}
	m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m.Update(completed{turn: m.current})
	n := savedChat(t, s.home, s.dir)
	n.media = fixtureMedia(t)
	enter(n, "/recover")
	enter(n, "/recover 1")
	if enter(n, "/pending resume") == nil || n.current.Text != "my request" || len(n.media.active) != 0 {
		t.Fatal("unexpected recovered images", n.note)
	}
}

func TestClipboardTruncated(t *testing.T) {
	s := fixtureMedia(t)
	pngData, _ := s.clipboard(t.Context())
	s.clipboard = func(context.Context) ([]byte, error) { return pngData[:len(pngData)-8], nil }
	m := &chat{ctx: t.Context(), media: s}
	m.Update(enter(m, "/image")())
	if len(s.staged) > 0 {
		t.Fatal("accepted truncated clipboard data")
	}
}
