package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var errTruncated = errors.New("프로젝트 목록 일부만 확인")

func inspectProject(ctx context.Context, dir string, limit int) (string, error) {
	start := time.Now()
	files, dirs := 0, 0
	truncated := false
	counts := map[string]int{}
	var order []string
	var walk func(string, int)
	walk = func(rel string, depth int) {
		if depth > 48 || files+dirs >= limit {
			truncated = true
			return
		}
		entries, e := os.ReadDir(filepath.Join(dir, rel))
		if e != nil {
			truncated = true
			return
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			if files+dirs >= limit {
				truncated = true
				return
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") && name != ".ollacode" {
				continue
			}
			switch name {
			case "node_modules", "dist", "build", "venv", "__pycache__", "target":
				continue
			}
			path := filepath.Join(rel, name)
			info, e := entry.Info()
			if e != nil {
				truncated = true
				continue
			}
			if jscompat.IsLink(filepath.Join(dir, path), info) {
				continue
			}
			if entry.IsDir() {
				dirs++
				walk(path, depth+1)
				continue
			}
			files++
			ext := strings.ToLower(filepath.ToSlash(path[strings.LastIndexByte(path, '.')+1:]))
			if jscompat.Len(ext) < 10 {
				if counts[ext] == 0 {
					order = append(order, ext)
				}
				counts[ext]++
			}
		}
	}
	walk("", 0)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	slices.SortStableFunc(order, func(a, b string) int { return counts[b] - counts[a] })
	for _, k := range order[min(10, len(order)):] {
		delete(counts, k)
	}
	raw, err := json.Marshal(map[string]any{"files": files, "directories": dirs, "truncated": truncated, "ms": time.Since(start).Round(time.Millisecond).Milliseconds(), "extensions": counts})
	if truncated && err == nil {
		err = errTruncated
	}
	return string(raw), err
}

var scenarios = []string{
	"빈 테스트 폴더에서 시작하고 모델과 추론 수준을 바꾼 뒤 현재 값을 읽으세요.",
	"한글을 조합하고 여러 줄을 붙여 넣으세요. 창을 줄였다 키우고 초안을 확인하세요.",
	"긴 응답 도중 휠로 이전 내용을 읽고 입력 중인 문장으로 돌아오세요.",
	"두 요청을 예약하고 실행을 멈춘 뒤 두 번째 요청만 앞으로 옮기세요.",
	"대화에서 특정 답변을 찾아 복사하고 도구 기록을 펼쳤다 닫으세요.",
	"일회용 파일 두 개를 편집하고 한 줄을 수정 요청으로 만든 뒤 한 파일만 복원하세요.",
	"팀 작업 화면에서 각 모델의 상태를 보고 작업별 사용량을 확인하세요.",
}

func study(ctx context.Context, dir string, in io.Reader, out io.Writer) (string, error) {
	scanner := bufio.NewScanner(in)
	ask := func(prompt string) (string, error) {
		if _, err := fmt.Fprint(out, prompt); err != nil {
			return "", err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return "", err
			}
			return "", io.ErrUnexpectedEOF
		}
		return scanner.Text(), ctx.Err()
	}
	fmt.Fprintln(out, "별도 터미널에서 일회용 프로젝트를 사용하세요. 모델 호출에는 비용이 생길 수 있습니다. 응답은 현재 폴더에만 저장합니다.")
	terminal, err := ask("환경 번호 1 Windows Terminal / 2 CMD / 3 PowerShell / 4 VS Code / 5 기타 › ")
	if err != nil {
		return "", err
	}
	if len(terminal) != 1 || !strings.Contains("12345", terminal) {
		return "", errors.New("환경 번호 확인")
	}
	rows := []map[string]any{}
	attempts, success, total := 0, 0, 0
	for _, task := range scenarios {
		if _, err = ask(task + "  Enter 시작"); err != nil {
			return "", err
		}
		start := time.Now()
		for {
			a, e := ask("성공 y / 실패 n / 건너뜀 s 와 편의성 1~5 (예 y4, s1) › ")
			if e != nil {
				return "", e
			}
			if len(a) != 2 || !strings.Contains("yns", a[:1]) || a[1] < '1' || a[1] > '5' {
				continue
			}
			ease := int(a[1] - '0')
			rows = append(rows, map[string]any{"task": task, "result": a[:1], "ease": ease, "ms": time.Since(start).Milliseconds()})
			if a[0] != 's' {
				attempts++
				total += ease
			}
			if a[0] == 'y' {
				success++
			}
			break
		}
	}
	summary := map[string]any{"attempts": attempts, "success": success, "skipped": len(rows) - attempts, "ease": nil}
	if attempts > 0 {
		summary["ease"] = float64(total) / float64(attempts)
	}
	file := "study-" + atomicfile.UUID() + ".json"
	f, err := os.OpenFile(filepath.Join(dir, file), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	data := map[string]any{"version": version, "terminal": terminal, "rows": rows, "summary": summary}
	if err = errors.Join(json.NewEncoder(f).Encode(data), f.Close()); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s · 성공 %d/%d · 건너뜀 %d", file, success, attempts, len(rows)-attempts), nil
}
