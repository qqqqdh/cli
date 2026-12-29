package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
var windevCommand = command{"windev", "Windows 개발 환경 진단 · /windev [diagnose] [경로] · 읽기 전용", false, runWindev}

const (
	windevMaxFiles = 500
	windevMaxBytes = 1 << 20
)

var windevScripts = map[string]bool{".ps1": true, ".psm1": true, ".psd1": true, ".bat": true, ".cmd": true}

type windevFinding struct {
	path, kind, level, note string
}

func runWindev(m *chat, _ string, arg string) (tea.Cmd, error) {
	source := "ollama"
	if m.ext != nil {
		source = m.ext.source
	}
	p, err := m.media.home.Policy(source)
	if err != nil {
		return nil, err
	}
	if p.Denied("read") {
		return nil, errors.New("사용자 정책으로 파일 읽기가 차단돼 /windev 를 실행할 수 없습니다")
	}
	if op, rest := splitArg(arg); op == "diagnose" {
		arg = rest
	} else if strings.HasPrefix(op, "--") {
		return nil, errors.New("사용법 · /windev [diagnose] [경로]")
	}
	target := m.media.dir
	if arg != "" {
		target = arg
		if !filepath.IsAbs(target) {
			target = filepath.Join(m.media.dir, target)
		}
	}
	if _, err := os.Stat(target); err != nil {
		return nil, fmt.Errorf("경로를 찾을 수 없습니다 · %s", arg)
	}
	return m.work("windev", func(ctx context.Context) (string, error) {
		return windevReport(ctx, target)
	}), nil
}

func windevReport(ctx context.Context, target string) (string, error) {
	var b strings.Builder
	b.WriteString("Windows 개발 환경 진단 · 읽기 전용\n")
	acp, in, out := windevCodePages()
	fmt.Fprintf(&b, "셸 · Windows PowerShell %s · PowerShell 7 %s\n", windevShell(ctx, "powershell"), windevShell(ctx, "pwsh"))
	if acp == 0 {
		b.WriteString("코드 페이지 · Windows가 아니어서 확인하지 않았습니다\n")
	} else {
		fmt.Fprintf(&b, "코드 페이지 · 시스템 %s · 콘솔 입력 %s · 출력 %s\n", windevCP(acp), windevCP(in), windevCP(out))
	}
	b.WriteString("경로 · " + windevPathNote(target) + "\n")
	findings, scanned, partial, err := windevScan(ctx, target, out)
	if err != nil {
		return "", err
	}
	warn := 0
	for _, f := range findings {
		if f.level == "주의" {
			warn++
		}
	}
	fmt.Fprintf(&b, "스크립트 %d개 검사 · 주의 %d개", scanned, warn)
	if partial {
		fmt.Fprintf(&b, " · 최대 %d개까지만 검사", windevMaxFiles)
	}
	b.WriteString("\n")
	for _, f := range findings {
		fmt.Fprintf(&b, "  %s %s · %s · %s\n", f.level, f.path, f.kind, f.note)
	}
	b.WriteString(".gitattributes · " + windevAttributes(target) + "\n")
	b.WriteString("파일과 시스템 설정은 수정하지 않았습니다.")
	return b.String(), nil
}

func windevShell(ctx context.Context, name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return "없음"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", "$PSVersionTable.PSVersion.ToString()").Output()
	if v := strings.TrimSpace(string(raw)); err == nil && v != "" && len(v) < 40 {
		return v
	}
	return "있음 · 버전 확인 실패"
}

func windevCP(cp uint32) string {
	switch cp {
	case 949:
		return "949(CP949)"
	case 65001:
		return "65001(UTF-8)"
	}
	return fmt.Sprint(cp)
}

// Korean paths are valid. Only describe what may need quoting or a BOM.
func windevPathNote(path string) string {
	var parts []string
	for _, r := range path {
		if r > 127 {
			parts = append(parts, "비ASCII 문자 포함(정상, 스크립트 인코딩에 주의)")
			break
		}
	}
	if strings.Contains(path, " ") {
		parts = append(parts, "공백 포함(명령에서 따옴표 필요)")
	}
	if len(parts) == 0 {
		return "특이 사항 없음"
	}
	return strings.Join(parts, " · ")
}

func windevClassify(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return "utf8-bom"
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		return "utf16le"
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		return "utf16be"
	}
	ascii := true
	for _, c := range b {
		if c > 127 {
			ascii = false
			break
		}
	}
	if ascii {
		return "ascii"
	}
	if utf8.Valid(b) {
		return "utf8"
	}
	return "legacy"
}

var windevKinds = map[string]string{"utf8-bom": "UTF-8(BOM)", "utf8": "UTF-8(BOM 없음)", "utf16le": "UTF-16 LE", "utf16be": "UTF-16 BE", "legacy": "UTF-8 아님(CP949 추정)"}

// windevRisk returns a level and note, or "" when the file is safe.
func windevRisk(ext, kind string, consoleCP uint32) (string, string) {
	switch ext {
	case ".ps1", ".psm1", ".psd1":
		switch kind {
		case "utf8":
			return "주의", "PowerShell 5.1은 BOM 없는 UTF-8을 시스템 코드 페이지로 읽어 한글이 깨집니다 · 두 버전 모두 쓰면 UTF-8(BOM) 권장"
		case "legacy":
			return "주의", "PowerShell 7은 UTF-8로 읽어 한글이 깨집니다"
		case "utf16le", "utf16be":
			return "참고", "실행은 되지만 Git 차이가 바이너리로 보일 수 있습니다"
		}
	case ".bat", ".cmd":
		switch kind {
		case "utf8-bom":
			return "주의", "cmd가 BOM을 명령의 일부로 읽어 첫 줄이 실패할 수 있습니다"
		case "utf16le", "utf16be":
			return "주의", "cmd는 UTF-16 배치 파일을 실행하지 못합니다"
		case "utf8":
			if consoleCP == 65001 {
				return "참고", "현재 콘솔은 65001이라 정상이지만 다른 코드 페이지 콘솔에서는 한글이 깨집니다"
			}
			return "주의", "cmd는 콘솔 코드 페이지로 읽어 한글이 깨집니다 · chcp 65001 이후 실행하거나 CP949로 저장"
		case "legacy":
			return "참고", "코드 페이지 949 콘솔에서만 한글이 정상입니다"
		}
	}
	return "", ""
}

func windevScan(ctx context.Context, root string, consoleCP uint32) ([]windevFinding, int, bool, error) {
	var findings []windevFinding
	scanned, partial := 0, false
	stop := errors.New("limit")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if d.IsDir() {
			if path != root && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		if !windevScripts[ext] || !d.Type().IsRegular() {
			return nil
		}
		if scanned >= windevMaxFiles {
			partial = true
			return stop
		}
		scanned++
		rel, e := filepath.Rel(root, path)
		if e != nil || rel == "." {
			rel = filepath.Base(path)
		}
		f, e := os.Open(path)
		if e != nil {
			findings = append(findings, windevFinding{rel, "읽기 실패", "참고", e.Error()})
			return nil
		}
		data, e := io.ReadAll(io.LimitReader(f, windevMaxBytes+1))
		f.Close()
		if e != nil {
			findings = append(findings, windevFinding{rel, "읽기 실패", "참고", e.Error()})
			return nil
		}
		if len(data) > windevMaxBytes {
			findings = append(findings, windevFinding{rel, "1 MiB 초과", "참고", "검사하지 않았습니다"})
			return nil
		}
		kind := windevClassify(data)
		if level, note := windevRisk(ext, kind, consoleCP); level != "" {
			findings = append(findings, windevFinding{rel, windevKinds[kind], level, note})
		}
		return nil
	})
	if errors.Is(err, stop) {
		err = nil
	}
	return findings, scanned, partial, err
}

// Look from the target up to the repository root. Report, never edit.
func windevAttributes(target string) string {
	dir := target
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		if data, err := os.ReadFile(filepath.Join(dir, ".gitattributes")); err == nil {
			if strings.Contains(string(data), "*.ps1") {
				return "있음 · *.ps1 규칙 포함"
			}
			return "있음 · *.ps1 규칙 없음(인코딩·줄바꿈 규칙 검토 권장)"
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return "없음"
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "없음"
		}
		dir = parent
	}
}
