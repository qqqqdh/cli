package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/tools"
)

func copyText(ctx context.Context, s string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", "clip.exe"))
		var b bytes.Buffer
		if err := binary.Write(&b, binary.LittleEndian, utf16.Encode([]rune(s))); err != nil {
			return err
		}
		cmd.Stdin = &b
	case "darwin":
		cmd = exec.CommandContext(ctx, "pbcopy")
	default:
		if _, err := exec.LookPath("wl-copy"); err == nil {
			cmd = exec.CommandContext(ctx, "wl-copy")
		} else {
			cmd = exec.CommandContext(ctx, "xclip", "-selection", "clipboard")
		}
	}
	if cmd.Stdin == nil {
		cmd.Stdin = strings.NewReader(s)
	}
	return cmd.Run()
}
func (m *chat) localFiles(name, arg string) (tea.Cmd, error) {
	home, dir := m.media.home, m.media.dir
	policy, err := home.Policy("ollama")
	if err != nil {
		return nil, err
	}
	switch name {
	case "rewind":
		e := m.editor
		if e == nil || e.last == nil || e.rewindAt < 1 || e.rewindAt >= len(m.a.Messages) {
			return nil, errors.New("복원할 대화 편집이 없습니다.")
		}
		m.panel = &page{title: "파일과 대화 복원", lines: []string{e.file, fmt.Sprintf("대화 메시지 %d개 제거", len(m.a.Messages)-e.rewindAt)}, confirmLabel: "복원", confirm: func() tea.Cmd {
			at := e.rewindAt
			if err := e.undo(m.ctx); err != nil {
				m.note = err.Error()
				return nil
			}
			m.a.Messages = m.a.Messages[:at]
			m.a.Checkpoint = nil
			m.retry = nil
			m.setTranscript(session.Markdown(m.a.Messages))
			m.note = "파일과 대화를 복원했습니다."
			if err := m.save(); err != nil {
				m.note = err.Error()
			}
			return nil
		}}
	case "copy":
		s := lastAnswer(m.a)
		if s == "" {
			return nil, errors.New("복사할 응답이 없습니다.")
		}
		return m.work(name, func(ctx context.Context) (string, error) {
			if err := copyText(ctx, s); err != nil {
				return "", err
			}
			return "클립보드 복사 완료", nil
		}), nil
	case "export":
		if arg == "" {
			arg = "ollacode-" + atomicfile.UUID()[:12] + ".md"
		}
		if policy.Denied("write") || policy.HasSandbox || !filepath.IsLocal(arg) || !strings.EqualFold(filepath.Ext(arg), ".md") {
			return nil, errors.New("저장 가능한 프로젝트 내부 .md 경로를 지정하세요.")
		}
		if err := permission.RestrictedPath(dir, arg); err != nil {
			return nil, err
		}
		if _, err := permission.SafePath(dir, arg); err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		f, err := root.OpenFile(arg, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, err = f.WriteString(session.Markdown(m.a.Messages))
		err = errors.Join(err, f.Close())
		if err != nil {
			return nil, err
		}
		m.note = "Markdown 저장 · " + arg
	case "memory", "edit":
		if name == "memory" {
			if arg == "" {
				m.panel = &page{title: "메모리", lines: []string{"프로젝트 AGENTS.md", "사용자 AGENTS.md"}, pick: func(i int) {
					_, e := m.localFiles(name, []string{"project", "user"}[i])
					if e != nil {
						m.note = e.Error()
					}
				}}
				return nil, nil
			}
			if arg == "user" {
				if policy.HasSandbox || policy.Denied("read") {
					return nil, errors.New("사용자 메모리 접근 제한")
				}
				dir = home.Dir()
			} else if arg != "project" {
				return nil, errors.New("/memory project|user")
			}
			arg = "AGENTS.md"
		}
		data, err := readBounded(home, dir, arg, 4<<20)
		if name == "memory" && errors.Is(err, os.ErrNotExist) {
			data = nil
		} else if err != nil {
			return nil, err
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil, errors.New("UTF-8 텍스트 파일만 열 수 있습니다.")
		}
		if name == "memory" {
			m.panel = &page{title: filepath.Join(dir, arg), lines: strings.Split(string(data), "\n"), confirmLabel: "편집", confirm: func() tea.Cmd {
				cmd, e := m.openEditor(dir, arg, data)
				if e != nil {
					m.note = e.Error()
				}
				return cmd
			}}
			return nil, nil
		}
		return m.openEditor(dir, arg, data)
	}
	return nil, nil
}

type editedFile struct {
	dir, file     string
	before, after []byte
	err           error
}

func (m *chat) openEditor(dir, file string, data []byte) (tea.Cmd, error) {
	if err := m.checkDirectEdit(dir, file); err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp("", "ollacode-edit-")
	if err != nil {
		return nil, err
	}
	target := filepath.Join(temp, "draft.txt")
	if err = os.WriteFile(target, data, 0600); err != nil {
		os.Remove(temp)
		return nil, err
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "vi"
		if runtime.GOOS == "windows" {
			editor = "notepad.exe"
		}
	}
	return tea.ExecProcess(exec.CommandContext(m.ctx, editor, target), func(err error) tea.Msg {
		defer os.Remove(temp)
		defer os.Remove(target)
		var b []byte
		if err == nil {
			b, err = readBounded(m.media.home, temp, "draft.txt", 4<<20)
		}
		return editedFile{dir, file, data, b, err}
	}), nil
}
func (m *chat) checkDirectEdit(dir, file string) error {
	policy, err := m.media.home.Policy("ollama")
	if err != nil {
		return err
	}
	if policy.Denied("write") || policy.Denied("edit") || policy.HasSandbox {
		return errors.New("직접 편집 정책 제한")
	}
	if dir == m.media.home.Dir() && file == "AGENTS.md" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return allowedFile(policy, dir, file)
}
func (m *chat) finishEditor(v editedFile) {
	if v.err != nil {
		m.note = v.err.Error()
		return
	}
	if bytes.Equal(v.before, v.after) {
		m.note = "변경 없음"
		return
	}
	if !utf8.Valid(v.after) || bytes.IndexByte(v.after, 0) >= 0 {
		m.note = "UTF-8 텍스트만 저장할 수 있습니다."
		return
	}
	m.panel = &page{title: v.file, lines: editLines(v.file, string(v.before), string(v.after), m.cols()+1), confirmLabel: "저장", confirm: func() tea.Cmd {
		if err := m.checkDirectEdit(v.dir, v.file); err != nil {
			m.note = err.Error()
			return nil
		}
		args, _ := jscompat.From(map[string]string{"path": v.file, "content": string(v.after)})
		plan, err := tools.Prepare("write_file", v.dir, args.Bytes(), false)
		if err != nil {
			m.note = err.Error()
			return nil
		}
		old := plan.Edit.Before
		if old == nil && v.before != nil || old != nil && (v.before == nil || *old != string(v.before)) {
			m.note = "외부 변경 감지 · 저장 중단"
			return nil
		}
		if _, err = plan.Run(m.ctx); err != nil {
			m.note = err.Error()
		} else {
			m.note = "저장 완료 · " + v.file
		}
		return nil
	}}
}
