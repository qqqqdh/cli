package main

import (
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestLiteCommand(t *testing.T) {
	t.Cleanup(func() { provider.SetLimit(0) })
	m := nativeChat(t)
	m.a.KeepAlive, _ = jscompat.From("30m")
	if got := nativeRun(t, m, "/lite"); !strings.Contains(got, "상태 · 꺼짐") || !strings.Contains(got, "제한 없음") || !strings.Contains(got, "모델 유지 · 30m") {
		t.Fatal(got)
	}
	m.task = func() {}
	if _, err := m.dispatch("/lite on"); err == nil {
		t.Fatal("changed while busy")
	}
	m.task = nil
	got := nativeRun(t, m, "/lite on")
	if limit, _, _ := provider.Load(); limit != 1 || m.a.KeepAlive.Text() != liteKeepAlive {
		t.Fatal(limit, m.a.KeepAlive.Text())
	}
	for _, s := range []string{"상태 · 켜짐", "외부 CLI 동시 실행 · 1개 · 실행 중 0 · 대기 0", "모델 유지 · 1m", "원래 모델 유지 · 30m", "검사는 생략하지 않습니다"} {
		if !strings.Contains(got, s) {
			t.Fatalf("missing %q\n%s", s, got)
		}
	}
	nativeRun(t, m, "/lite on") // idempotent: must not overwrite the saved value
	nativeRun(t, m, "/lite off")
	if limit, _, _ := provider.Load(); limit != 0 || m.a.KeepAlive.Text() != "30m" {
		t.Fatal("not restored", limit, m.a.KeepAlive.Text())
	}
	if _, err := m.dispatch("/lite fast"); err == nil {
		t.Fatal("bad argument accepted")
	}
}
