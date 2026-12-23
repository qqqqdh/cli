package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func testServer(t *testing.T) Server {
	t.Helper()
	t.Setenv("OLLACODE_CLI_ISOLATION", "native")
	return Server{Home: config.Home(t.TempDir()), Dir: t.TempDir(), Idle: 250 * time.Millisecond,
		Run: func(context.Context, string, provider.Request) (provider.Result, error) {
			t.Error("unexpected provider call")
			return provider.Result{}, context.Canceled
		}}
}

func serviceCmd(t *testing.T, s Server, input string) string {
	t.Helper()
	got, err := s.Command(t.Context(), input)
	if err != nil {
		t.Fatal(input, err)
	}
	return got
}

func TestServiceLogin(t *testing.T) {
	s := testServer(t)
	exe := filepath.Join(string(s.Home), "program & files", "ollacode")
	for _, platform := range []string{"windows", "linux", "darwin"} {
		entry, err := s.loginEntry(platform, exe, string(s.Home))
		if err != nil {
			t.Fatal(err)
		}
		key, err := config.ProjectKey(s.Dir)
		if err != nil || !strings.Contains(entry.text, "service-login") || !strings.Contains(entry.text, key) || !strings.Contains(entry.file, key[:16]) {
			t.Fatal(platform, entry, err)
		}
		if platform == "darwin" && !strings.Contains(entry.text, "&amp;") {
			t.Fatal(entry.text)
		}
		for _, action := range []string{"on", "on", "status", "off", "off", "on"} {
			out, err := entry.apply(action)
			if err != nil || strings.Contains(out, " OFF ") != (action == "off") {
				t.Fatal(platform, action, out, err)
			}
		}
		if err := os.WriteFile(entry.file, []byte("user modified"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"on", "off"} {
			if _, err := entry.apply(action); err == nil {
				t.Fatal("accepted modified startup entry")
			}
		}
		if b, err := os.ReadFile(entry.file); err != nil || string(b) != "user modified" {
			t.Fatal(err, string(b))
		}
	}
	for _, path := range []string{"a%b", "line\nbreak", "a\"b"} {
		if _, err := s.loginEntry("windows", path, string(s.Home)); err == nil {
			t.Fatal(path)
		}
	}
}

func TestServiceCommands(t *testing.T) {
	s := testServer(t)
	if got := serviceCmd(t, s, ""); got != "서버 꺼짐" {
		t.Fatal(got)
	}
	for _, input := range []string{"submit a | | c", "submit a | b", "show ../escape", "cancel 1234567890AB", "send"} {
		if _, err := s.Command(t.Context(), input); err == nil {
			t.Fatal(input)
		}
	}
	id := serviceCmd(t, s, "submit a | token=example123 | c")
	if !jobID.MatchString(id) {
		t.Fatal(id)
	}
	if got := serviceCmd(t, s, "status"); got != "서버 꺼짐\n"+id+" · 대기 ·  a | token=[REDACTED] | c" {
		t.Fatal(got)
	}
	if _, err := s.Command(t.Context(), "retry "+id); err == nil {
		t.Fatal("retried waiting task")
	}
	serviceCmd(t, s, "send "+id+" more   password=example123")
	dir, _ := s.Home.Storage(s.Dir, "service")
	if b, err := os.ReadFile(filepath.Join(dir, id+".json.messages")); err != nil || string(b) != "more password=[REDACTED]\n" {
		t.Fatal(string(b), err)
	}
	serviceCmd(t, s, "cancel "+id)
	if err := s.Serve(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := serviceCmd(t, s, "show "+id); !strings.HasPrefix(got, "취소\n") {
		t.Fatal(got)
	}
	other := serviceCmd(t, s, "retry "+id)
	if other == id || !jobID.MatchString(other) {
		t.Fatal(other)
	}
	t.Setenv("OLLACODE_CLI_ISOLATION", "docker")
	if err := s.Serve(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := serviceCmd(t, s, "show "+other); !strings.Contains(got, "격리 모드가 달라 시작하지 않음") {
		t.Fatal(got)
	}
}

func TestServiceCorruptRecord(t *testing.T) {
	s := testServer(t)
	dir, err := s.storage()
	if err != nil {
		t.Fatal(err)
	}
	id := "0123456789ab"
	file := filepath.Join(dir, id+".json")
	for _, extra := range []string{`"team":{"id":"old"}`, `"isolation":true`, `"id":"../different"`} {
		raw := `{"id":"0123456789ab","state":"진행","goal":"a | b | c","lines":[],` + extra + "}"
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if got := serviceCmd(t, s, "status"); got != "서버 꺼짐" {
			t.Fatalf("malformed task eligible for recovery: %s", got)
		}
		if _, err := s.Command(t.Context(), "retry "+id); err == nil {
			t.Fatal("retried malformed record")
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != raw {
			t.Fatal("record changed", err)
		}
	}
}

func TestServiceRecovery(t *testing.T) {
	s := testServer(t)
	dir, _ := s.Home.Storage(s.Dir, "service")
	teams, _ := s.Home.Storage(s.Dir, "teams")
	teamID := "abcdefff-123"
	if err := os.MkdirAll(filepath.Join(teams, teamID), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(teams, teamID, "state.json"), []byte(`{"status":"적용 대기"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		team              string
		recovered, cancel bool
		want              string
	}{
		{"", false, false, "대기"}, {"", true, false, "실패"}, {"01234567-abc", false, false, "실패"},
		{teamID, false, false, "검토 완료"}, {teamID, false, true, "취소"},
	} {
		id := serviceCmd(t, s, "submit a | b | c")
		file := filepath.Join(dir, id+".json")
		j, err := readTask(file)
		if err != nil {
			t.Fatal(err)
		}
		_ = j.Set("state", "진행")
		if tc.team != "" {
			_ = j.Set("team", tc.team)
		}
		if tc.recovered {
			_ = j.Set("recovered", true)
		}
		if err := saveTask(file, j); err != nil {
			t.Fatal(err)
		}
		if tc.cancel {
			serviceCmd(t, s, "cancel "+id)
		}
		if !strings.Contains(serviceCmd(t, s, "status"), id+" · 중단") {
			t.Fatal("missing interrupted task")
		}
		if err := s.recoverTask(file, j); err != nil {
			t.Fatal(err)
		}
		restored, err := readTask(file)
		if err != nil || restored.state() != tc.want {
			t.Fatal(tc, err, restored.state())
		}
		if tc.want == "대기" && !restored.Get("recovered").Truthy() {
			t.Fatal("unbounded retry")
		}
	}
}
