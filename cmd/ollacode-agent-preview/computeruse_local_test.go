package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
)

func TestDesktopLocalPlan(t *testing.T) {
	p, err := parseLocalDesktop(`주문 창에서 배송지 :: 도시에 "서울 01" 입력; 확인 클릭`)
	if err != nil || p.Window != "주문" || len(p.Actions) != 2 || p.Actions[0]["text"] != "서울 01" || p.Actions[1]["action"] != "invoke" {
		t.Fatal(p, err)
	}
	for _, s := range []string{`주문 창에서 승인 클릭; `, `주문 창에서 번호에 "0" 입력; 관리자 실행`, `주문 창에서 승인 클릭` + strings.Repeat("; 승인 클릭", 12), `주문 창에서 값에 "abc 입력`, `주문 창에서 값에 "a" 입력; 키 입력`} {
		if _, err := parseLocalDesktop(s); err == nil {
			t.Fatal(s)
		}
	}
}

func TestDesktopKoreanRouting(t *testing.T) {
	m := &chat{media: &media{home: config.Home(t.TempDir())}}
	for _, tc := range []struct {
		goal                   string
		physical, local, fails bool
	}{
		{`메모장 창에서 제목에 "회의" 넣어줘`, false, true, false},
		{`메모장 창에서 제목에 "회의" 입력; 그 다음 저장해줘`, false, false, false},
		{`메모장 창에서 제목에 "회의" 입력`, false, true, false},
		{`메모장 창에서 확인 클릭`, true, false, false},
		{`--local 메모장 창에서 제목에 "회의" 작성해줘`, false, true, true},
		{`--local 메모장 창에서 제목에 "회의" 입력; 그 다음 저장해줘`, false, true, true},
		{`--run 없는작업`, false, true, true},
	} {
		p, local, err := m.localDesktopPlan(tc.goal, tc.physical)
		if local != tc.local || (err != nil) != tc.fails || ((!local || err != nil) && len(p.Actions) != 0) {
			t.Errorf("%q local=%t steps=%d err=%v", tc.goal, local, len(p.Actions), err)
		}
	}
}

func TestDesktopTemplate(t *testing.T) {
	home := config.Home(t.TempDir())
	p, err := parseLocalDesktop(`메모장 창에서 텍스트 편집기에 "729" 입력; 텍스트 편집기에 "314" 입력`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = desktopTemplate(home, "주문", &p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"주문", "../escape", "", "a.b"} {
		if _, err = desktopTemplate(home, name, &p); err == nil {
			t.Fatal(name)
		}
	}
	got, err := desktopTemplate(home, "주문", nil)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	file := filepath.Join(home.Dir(), "computeruse", "task-주문.plan")
	data, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(data), "텍스트 편집기") {
		t.Fatal("unprotected template", err)
	}
	if err = os.WriteFile(file, []byte(`{"window":"a","actions":[{"action":"invoke","control":"ok"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = desktopTemplate(home, "주문", nil); err == nil {
		t.Fatal("plaintext injected")
	}
}

func TestDesktopV7(t *testing.T) {
	m := &chat{media: &media{home: config.Home(t.TempDir())}, ext: &extensions{source: "codex"}}
	h := m.media.home
	path := h.UserConfig()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"policies":{"codex":{"network":false,"model":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if m.desktopPolicy(true) == nil || m.desktopActionPolicy(true, true) != nil {
		t.Fatal("model policy")
	}
	task := `주문 창에서 값에 "a;b\";c" 넣어줘; 확인 클릭해줘`
	if err := m.desktopTemplates("--save", "예시 "+task); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		p, e := desktopTemplate(h, "예시", nil)
		if e != nil || p.Actions[0]["text"] != want {
			t.Fatal(p, e)
		}
	}
	check(`a;b";c`)
	if err := m.desktopTemplates("--list", ""); err != nil || !strings.Contains(m.note, "예시") {
		t.Fatal(err, m.note)
	}
	if err := m.desktopTemplates("--update", `예시 주문 창에서 값에 "새 값" 써줘`); err != nil {
		t.Fatal(err)
	}
	check(`a;b";c`)
	m.panel.confirm()
	check("새 값")
	if err := m.desktopTemplates("--delete", "예시"); err != nil {
		t.Fatal(err)
	}
	check("새 값")
	if err := os.WriteFile(path, []byte(`{"policies":{"codex":{"write":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.panel.confirm()
	check("새 값")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.desktopTemplates("--delete", "예시"); err != nil {
		t.Fatal(err)
	}
	m.panel.confirm()
	if _, err := desktopTemplate(h, "예시", nil); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	b := &desktopBatch{}
	if !b.acceptTab("one") || !b.acceptTab("one") || b.acceptTab("two") || b.acceptTab("") {
		t.Fatal("tab changed")
	}
}
