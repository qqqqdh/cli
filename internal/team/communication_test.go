package team

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestTeamBlockerSurvivesRestart(t *testing.T) {
	root, plan, opt := setupTeam(t)
	ctx := t.Context()
	plan["codex"] = Task{Task: "consumer", After: []string{"claude"}}
	var prompt, review string
	opt.Launch = func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			review = req.Prompt
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		out := filepath.Join(req.Dir, ".ollacode-"+filepath.Base(filepath.Dir(req.Dir))+".outbox")
		switch name {
		case "claude":
			if err := os.WriteFile(out, []byte("!block codex 만료 토큰 오류\n"), 0600); err != nil {
				return provider.Result{}, err
			}
		case "codex":
			prompt = req.Prompt
			if err := os.WriteFile(out, []byte("!reply 1 수정 확인 요청\n"), 0600); err != nil {
				return provider.Result{}, err
			}
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name+".txt"), []byte(name+"\n"), 0600)
	}
	r, err := Start(ctx, root, plan, opt)
	if err != nil {
		t.Fatal(err)
	}
	for _, choose := range []func(string) string{nil, func(p string) string { return parts(p, fileStart)[0] }} {
		if err := r.Apply(ctx, choose); err == nil || !strings.Contains(err.Error(), "#1") {
			t.Fatalf("미해결 차단 적용 결과 = %v", err)
		}
	}
	unchanged(t, root)
	if !strings.Contains(prompt, "만료 토큰 오류") || !strings.Contains(review, "만료 토큰 오류") {
		t.Fatal("미해결 메시지 누락")
	}
	id := filepath.Base(r.Dir())
	r, release, err := Open(ctx, root, id, opt, r)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = r.Apply(ctx, nil); err == nil || !strings.Contains(err.Error(), "#1") {
		t.Fatal(err)
	}
	if r.Resolve(ctx, 1, "") == nil {
		t.Fatal("missing reason")
	}
	r.opt.Confirm = func(string, string) bool { return false }
	if r.Resolve(ctx, 1, "취소") == nil || r.state.Mail.Items[0].Resolved != 0 {
		t.Fatal("cancel")
	}
	r.opt.Confirm = opt.Confirm
	if err = r.Resolve(ctx, 1, "검증 완료"); err != nil {
		t.Fatal(err)
	}
	if r.Apply(ctx, nil) == nil {
		t.Fatal("stale review")
	}
	if err = r.Review(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
}
func TestMailDeliveryRecovery(t *testing.T) {
	h, d := room(t)
	r := &Run{dir: d, state: record{Status: "작업 중", Mail: newTeamMail()}}
	if err := r.save(""); err != nil {
		t.Fatal(err)
	}
	if _, err := Post(h, string(h), testID, "all", "one"); err != nil {
		t.Fatal(err)
	}
	p, err := Snapshot(t.Context(), h, string(h), testID)
	if err != nil || !strings.Contains(p.Message, "미전달") {
		t.Fatal(p, err)
	}
	dst := filepath.Join(d, "codex", prefix+".inbox")
	if err := os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if r.syncTeamMail(true) == nil {
		t.Fatal("expected delivery failure")
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(d, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	r = &Run{dir: d}
	if err = json.Unmarshal(data, &r.state); err != nil {
		t.Fatal(err)
	}
	if err = r.syncTeamMail(true); err != nil {
		t.Fatal(err)
	}
	if len(r.state.Mail.Items) != 1 || len(r.state.Mail.Items[0].Delivered) != 3 {
		t.Fatal(r.state.Mail)
	}
	for _, name := range workers {
		data, err = os.ReadFile(filepath.Join(d, name, prefix+".inbox"))
		if err != nil || strings.Count(string(data), "one") != 1 {
			t.Fatal(err, string(data))
		}
	}
	out := filepath.Join("claude", prefix+".outbox")
	put(t, d, out, strings.Repeat("@codex x\n", 59)+"!block codex overflow\n")
	if r.syncTeamMail(true) == nil || len(r.state.Mail.Items) != 1 {
		t.Fatal("overflow blocker")
	}
	put(t, d, out, strings.Repeat("x", mailLimit+1))
	if r.syncTeamMail(true) == nil {
		t.Fatal("oversize")
	}
	put(t, d, out, "!block codex unfinished")
	if r.syncTeamMail(true) == nil {
		t.Fatal("incomplete final line")
	}
}

func TestMailSummaryAndVersion(t *testing.T) {
	m := newTeamMail()
	for i := 0; i < 9; i++ {
		if err := m.command("claude", "!request codex "+strings.Repeat("가", 1100)); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.command("antigravity", "!block codex first"); err != nil {
		t.Fatal(err)
	}
	summary := m.summary("codex")
	if !strings.HasPrefix(summary, "#10 block") || !strings.Contains(summary, "+2") || len([]rune(summary)) > 2000 {
		t.Fatal(summary)
	}
	s := record{Mail: m, Workers: map[string]*attempt{"codex": {Provider: "claude"}}}
	p := s.progress(testID)
	if p.Rows[1].Unconfirmed != 10 || len(p.Rows[0].Pending) != 0 {
		t.Fatal("provider mismatch")
	}
	if !m.valid() {
		t.Fatal("current format")
	}
	m.Version++
	if m.valid() {
		t.Fatal("unknown format")
	}
}

func TestMailProtocol(t *testing.T) {
	h, d := room(t)
	r := &Run{dir: d, state: record{Status: "작업 중", Mail: newTeamMail()}}
	write := func(name, body string) { put(t, d, filepath.Join(name, prefix+".outbox"), body) }
	sync := func() {
		t.Helper()
		if err := r.syncTeamMail(false); err != nil {
			t.Fatal(err)
		}
	}
	raw := "!request codex 이름 확인"
	write("claude", raw[:len(raw)-1])
	sync()
	if len(r.state.Messages) != 0 {
		t.Fatal("partial input")
	}
	raw += "\n"
	write("claude", raw)
	sync()
	sync()
	if len(r.state.Messages) != 1 {
		t.Fatal(r.state.Messages)
	}
	write("antigravity", "!ack 1\n!resolve 1 fake\n")
	sync()
	if r.state.Mail.Items[0].Ack != 0 || r.state.Mail.Items[0].Resolved != 0 {
		t.Fatal("spoofed")
	}
	if r.state.Mail.Items[0].Delivered["claude"] != 0 {
		t.Fatal("sender is not the recipient")
	}
	write("codex", "!ack 1\n!ack 1\n!reply 1 확인\n")
	sync()
	if r.state.Mail.Items[0].Ack == 0 || len(r.state.Messages) != 2 || r.state.Mail.Items[1].ReplyTo != 1 {
		t.Fatal(r.state.Mail)
	}
	status, readErr := os.ReadFile(filepath.Join(d, "claude", prefix+".inbox"))
	if readErr != nil || !strings.Contains(string(status), "#1 request 확인") {
		t.Fatal(readErr, string(status))
	}
	write("claude", raw+"!resolve 1 재검증 완료\n"+raw)
	sync()
	if r.state.Mail.Items[0].Resolved == 0 || len(r.state.Messages) != 3 {
		t.Fatal(r.state.Mail)
	}
	if _, err := Post(h, string(h), testID, "all", "hello"); err != nil {
		t.Fatal(err)
	}
	sync()
	data, err := os.ReadFile(filepath.Join(d, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	r = &Run{dir: d}
	if err = json.Unmarshal(data, &r.state); err != nil {
		t.Fatal(err)
	}
	sync()
	if len(r.state.Messages) != 4 {
		t.Fatal(r.state.Messages)
	}
	for _, name := range workers {
		data, err = os.ReadFile(filepath.Join(d, name, prefix+".inbox"))
		if err != nil || strings.Count(string(data), "hello") != 1 {
			t.Fatal(err, string(data))
		}
	}
	write("claude", "@all overwrite\n")
	if r.syncTeamMail(true) == nil {
		t.Fatal("rewritten outbox")
	}
}
