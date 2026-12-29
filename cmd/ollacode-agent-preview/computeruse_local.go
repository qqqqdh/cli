package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

var templateName = regexp.MustCompile(`^[가-힣A-Za-z0-9_-]{1,48}$`)
var localSet = regexp.MustCompile(`^([^";\r\n]+?)에(?:는)?\s*("(?:[^"\\]|\\.)*")\s*(?:(?:입력(?:해\s*줘|하기)?|넣어\s*줘|써\s*줘)\s*(?:;|$)|(?:입력하고|넣고|쓰고)\s+)`)
var localButton = regexp.MustCompile(`^([^";\r\n]+?)\s+(?:(?:클릭(?:해\s*줘)?|누르기|눌러\s*줘)\s*(?:;|$)|(?:클릭하고|누르고)\s+)`)
var localSyntax = errors.New(`예시 · OCWeb 창에서 Number에 "729" 입력; Apply 클릭`)

// Consume every step or reject the entire request. Never guess field names.
func parseLocalDesktop(goal string) (desktopPlan, error) {
	window, body, ok := strings.Cut(goal, " 창에서 ")
	if !ok || strings.ContainsAny(window, ";\r\n\"") {
		return desktopPlan{}, localSyntax
	}
	parts := []any{strings.TrimSpace(window)}
	for {
		if len(parts) > 12 {
			return desktopPlan{}, localSyntax
		}
		step := strings.TrimSpace(body)
		var consumed string
		if m := localSet.FindStringSubmatch(step); m != nil {
			consumed = m[0]
			var value string
			if json.Unmarshal([]byte(m[2]), &value) != nil {
				return desktopPlan{}, localSyntax
			}
			parts = append(parts, []string{"set", strings.TrimSpace(m[1]), value})
		} else if m := localButton.FindStringSubmatch(step); m != nil {
			consumed = m[0]
			parts = append(parts, []string{"invoke", strings.TrimSpace(m[1])})
		} else {
			return desktopPlan{}, localSyntax
		}
		if consumed == step && !strings.HasSuffix(consumed, ";") {
			break
		}
		body = step[len(consumed):]
	}
	raw, _ := json.Marshal(parts)
	return compactDesktopPlan(string(raw))
}

const templatePrefix = "task-"

func desktopTemplate(home config.Home, name string, save *desktopPlan) (desktopPlan, error) {
	return changeDesktopTemplate(home, name, save, "")
}

func changeDesktopTemplate(home config.Home, name string, save *desktopPlan, mode string) (desktopPlan, error) {
	var zero desktopPlan
	if !templateName.MatchString(name) {
		return zero, errors.New("템플릿 이름은 한글·영문·숫자·밑줄·하이픈 1~48자입니다")
	}
	dir := filepath.Join(home.Dir(), "computeruse")
	if err := session.PrivateDirectory(dir); err != nil {
		return zero, err
	}
	file := filepath.Join(dir, templatePrefix+name+".plan")
	scope := "computeruse/" + name
	vault := session.NewVault(home)
	if mode == "--update" || mode == "--delete" {
		// Authenticate the existing file before either destructive operation.
		if _, err := desktopTemplate(home, name, nil); err != nil {
			return zero, err
		}
		if mode == "--delete" {
			return zero, os.Remove(file)
		}
	}
	if save != nil {
		data, err := json.Marshal(save)
		if err != nil {
			return zero, err
		}
		sealed, err := vault.Seal(string(data), scope)
		if err != nil {
			return zero, err
		}
		if mode == "--update" {
			return zero, atomicfile.Write(file, []byte(sealed), 0600)
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return zero, fmt.Errorf("템플릿 새로 저장 실패 · %w", err)
		}
		_, err = f.WriteString(sealed)
		return zero, errors.Join(err, f.Close())
	}
	info, err := os.Lstat(file)
	if err != nil {
		return zero, err
	}
	if !info.Mode().IsRegular() || jscompat.IsLink(file, info) || info.Size() > 2<<20 {
		return zero, errors.New("템플릿 파일 오류")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return zero, err
	}
	raw, err := vault.Unseal(string(data), scope)
	if err != nil || raw == string(data) {
		return zero, errors.New("템플릿 인증 실패")
	}
	return decodeDesktopPlan(raw, false)
}

func (m *chat) desktopTemplates(mode, goal string) error {
	home := m.media.home
	if err := m.desktopActionPolicy(mode != "--list", true); err != nil {
		return err
	}
	if mode == "--list" {
		if goal != "" {
			return localSyntax
		}
		dir := filepath.Join(home.Dir(), "computeruse")
		if err := session.PrivateDirectory(dir); err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		var names []string
		for _, e := range entries {
			n := strings.TrimSuffix(strings.TrimPrefix(e.Name(), templatePrefix), ".plan")
			if e.Name() == templatePrefix+n+".plan" && templateName.MatchString(n) && e.Type().IsRegular() {
				names = append(names, n)
			}
		}
		m.note = fmt.Sprintf("템플릿 %d개 · %s", len(names), strings.Join(names, ", "))
		return nil
	}
	name, task := splitArg(goal)
	var p desktopPlan
	if mode == "--delete" {
		if task != "" {
			return localSyntax
		}
	} else {
		var err error
		p, err = parseLocalDesktop(task)
		if err != nil {
			return err
		}
	}
	if mode == "--delete" || mode == "--update" {
		if _, err := desktopTemplate(home, name, nil); err != nil {
			return err
		}
		action := "덮어쓰기"
		if mode == "--delete" {
			action = "삭제"
		}
		m.panel = &page{title: "템플릿 " + action, lines: []string{name, task}, confirmLabel: action, confirm: func() tea.Cmd {
			err := m.desktopActionPolicy(true, true)
			if err == nil {
				_, err = changeDesktopTemplate(home, name, &p, mode)
			}
			if err != nil {
				m.note = err.Error()
			} else {
				m.note = "템플릿 " + action + " 완료 · " + name
			}
			return nil
		}}
		return nil
	}
	if _, err := desktopTemplate(home, name, &p); err != nil {
		return err
	}
	m.note = "템플릿 저장 완료 · 실행하려면 /computeruse --run " + name
	return nil
}
