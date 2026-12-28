package check

import (
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) string {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "sample.txt"), []byte("한글 본문\r\n둘째 줄"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "control.txt"), []byte("\x1b[31m빨강\x07"), 0600))
	return dir
}
func contains(s string, parts ...string) bool {
	for _, p := range parts {
		if strings.HasPrefix(p, "!") {
			if strings.Contains(s, p[1:]) {
				return false
			}
		} else if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func functional(t *testing.T, w, h int, scenes map[string]string) {
	r := open(t, fixture(t), w, h, "")
	n := 0
	check := func(name string, ok bool) {
		t.Helper()
		if !ok {
			t.Fatalf("%s\n%s", name, r.screen)
		}
		n++
	}
	act := func(name, key string, want ...string) {
		t.Helper()
		if key != "" {
			r.send(key)
		}
		r.until(func(s string) bool { return contains(s, want...) }, 30*time.Second)
		if !progress.MatchString(r.screen) {
			r.settle(65 * time.Millisecond)
		}
		check(name, contains(r.screen, want...))
		scenes[name] = r.screen
	}
	cmd := func(name, key, want string) {
		t.Helper()
		r.send(key)
		r.wait("❯ "+key+"▏", 15*time.Second)
		act(name, "\r", want)
	}
	check("start", contains(r.screen, "UI LAB", "대기 0", "❯ ▏"))
	scenes["start"] = r.screen
	cmd("model", "/model", "모델 선택 · ↑↓")
	act("modelMove", "\x1b[B", "› Claude")
	act("modelChange", "\r", "● Claude")
	cmd("ask", "/edit", "파일 편집 승인")
	check("singleApproval", strings.Count(r.screen, "파일 편집 승인") == 1)
	check("diffColors", r.vt.CellAt(2, 4).Style.Fg == ansi.Red && r.vt.CellAt(2, 5).Style.Fg == ansi.Green)
	act("allow", "y", "승인 완료", "!파일 편집 승인")
	cmd("askAgain", "/edit", "파일 편집 승인")
	act("reject", "n", "편집 거절")
	cmd("diff", "/diff", "+ return")
	act("closeDiff", "\x1b", "!+ return")
	cmd("history", "/history", "기록 6000")
	act("korean", "한글", "한글▏")
	act("left", "\x1b[D", "한▏글")
	act("insert", "국", "한국▏글")
	act("end", "\x1b[F", "한국글▏")
	draft := "한국글첫줄↵둘째▏"
	act("paste", "\x1b[200~첫줄\n둘째\x1b[201~", draft)
	act("wheelUp", "\x1b[<64;4;6M", "기록 5997", "!기록 6000", draft)
	act("wheelDown", "\x1b[<65;4;6M", "기록 6000")
	act("page", "\x1b[5~", "!기록 6000", "이전 기록")
	act("latest", "\x1b[F", "기록 6000")
	resize := func(name string, x, y int, approval bool) {
		r.resize(x, y)
		r.until(func(s string) bool {
			lines := strings.Split(s, "\n")
			if len(lines) != y || !strings.Contains(s, "\n"+strings.Repeat("─", x-1)+"\n") {
				return false
			}
			if approval {
				return strings.Count(s, "파일 편집 승인") == 1
			}
			return strings.Contains(lines[y-2], "대기 0") && strings.Contains(s, draft)
		}, 15*time.Second)
		if name != "" {
			n++
			scenes[name] = r.screen
		}
	}
	other := 60
	if w == 60 {
		other = 100
	}
	resize("resize", other, 22, false)
	resize("restoreSize", w, h, false)
	act("clear", "\x15", "❯ ▏")
	cmd("team", "/team", "진행 ")
	act("during", "예약", "예약▏")
	act("queue", "\r", "대기 1")
	act("stop", "\x1b", "중단됨", "보류 1")
	cmd("resume", "/resume", "진행 ")
	act("priorityDraft", "우선", "우선▏")
	act("priority", "\t", "❯ 우선", "❯ ▏", "진행 ")
	if !progress.MatchString(r.screen) {
		t.Fatal(r.screen)
	}
	act("cancel", "\x1b", "중단됨", "!진행 ", "매번 확인")
	if !strings.Contains(r.screen[strings.LastIndex(r.screen, "❯ 우선"):], "중단됨") {
		t.Fatal(r.screen)
	}
	for name, s := range scenes {
		if !strings.Contains(strings.Split(s, "\n")[0], "UI LAB") || strings.Count(s, "Ollacode") != 1 {
			t.Fatal(name, s)
		}
	}
	n++
	old := n
	cmd("readReal", "/read sample.txt", "한글 본문")
	if !regexp.MustCompile("1[ \\t]+한글 본문").MatchString(r.screen) {
		t.Fatal(r.screen)
	}
	cmd("readControl", "/read control.txt", "빨강")
	check("controlShown", contains(r.screen, "�[31m빨강") && !strings.Contains(r.raw.String(), "\x1b[31m빨강"))
	cmd("readDenied", "/read .env", "민감한 경로")
	cmd("readMissing", "/read none.txt", "ENOENT")
	cmd("askCancel", "/edit", "파일 편집 승인")
	r.send("초안아님")
	r.settle(80 * time.Millisecond)
	check("askKeepsFocus", contains(r.screen, "파일 편집 승인", "!초안아님"))
	act("cancelApproval", "\x1b", "승인 취소", "!파일 편집 승인")
	act("lateYesIsText", "y", "❯ y▏")
	act("clearLate", "\x15", "❯ ▏")
	cmd("askResize", "/edit", "파일 편집 승인")
	resize("approvalSurvivesResize", 90, 26, true)
	resize("", w, h, true)
	act("doubleYes", "yy", "승인 완료")
	act("clearDouble", "\x15", "❯ ▏")
	act("longPaste", "\x1b[200~"+long+"\x1b[201~", "끝문장▏")
	act("longSubmit", "\r", "진행 ", "❯ ▏")
	act("longCancel", "\x1b", "중단됨", "!진행 ")
	r.quit()
	check("exit", strings.Contains(r.raw.String(), "\x1b[?1049l"))
	check("normalBuffer", !r.vt.IsAltScreen())
	approved := map[string]bool{}
	ends := map[string]string{}
	emitted, applied, probes := 0, 0, 0
	for _, e := range r.events() {
		switch e.Kind {
		case "emit":
			emitted++
			if e.Type == "confirm" {
				probes++
				approved[e.RunID] = true
			}
		case "apply":
			applied++
		case "core":
			if e.Type == "tool:end" {
				if _, ok := ends[e.RunID]; ok {
					t.Fatal("duplicate end", e)
				}
				ends[e.RunID] = e.State
			}
		}
	}
	check("oneEndPerRun", len(ends) > 0)
	states := map[string]int{}
	for id := range approved {
		states[ends[id]]++
	}
	check("approvalsRunOnce", probes == 4 && states["success"] == 2 && states["cancelled"] == 1 && states["error"] == 1)
	check("noLostEvents", emitted == applied)
	if old != 34 || n-old != 22 {
		t.Fatal(fmt.Sprint("check counts ", old, " ", n-old))
	}
}
