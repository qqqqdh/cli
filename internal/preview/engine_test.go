package preview

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func start(t *testing.T) (*Engine, chan Event) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("한글"), 0o600)
	e, err := New(dir, "test", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	ch := make(chan Event, 1000)
	go e.Forward(func(ev Event) { ch <- ev })
	return e, ch
}

// until collects events up to the first one that matches.
func until(t *testing.T, ch chan Event, ok func(Event) bool) (all []Event) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case e := <-ch:
			if all = append(all, e); ok(e) {
				return
			}
		case <-timeout:
			t.Fatalf("기다리던 이벤트 없음: %+v", all)
		}
	}
}
func ended(e Event) bool { return e.Type == "run:end" }

func TestStreamThenQueue(t *testing.T) {
	e, ch := start(t)
	e.Submit("/stream")
	for i := range maxQueue {
		if !e.Submit("/read a.txt") {
			t.Fatal("예약 거부", i)
		}
	}
	if e.Submit("넘침") {
		t.Fatal("한도 초과 허용")
	}
	all := until(t, ch, ended)
	seq, steps := 0, 0
	for _, ev := range all {
		if ev.RunID == "" {
			continue
		}
		if seq++; ev.Seq != seq {
			t.Fatal("순서", ev.Seq, seq)
		}
		if ev.Type == "text" {
			steps++
		}
	}
	if steps != Steps {
		t.Fatal(steps)
	}
	for range maxQueue {
		all = until(t, ch, ended)
		if all[len(all)-1].State != "success" {
			t.Fatalf("%+v", all)
		}
	}
}

func TestReadIsRealAndGuarded(t *testing.T) {
	e, ch := start(t)
	for path, want := range map[string]string{"a.txt": "\t한글", ".env": "민감한 경로", "../x": "외부 경로"} {
		e.Submit("/read " + path)
		all := until(t, ch, ended)
		if !slices.ContainsFunc(all, func(ev Event) bool {
			return slices.ContainsFunc(ev.Rows, func(r Row) bool { return strings.Contains(r.Text, want) })
		}) {
			t.Fatalf("%s: %+v", path, all)
		}
	}
}

func TestApprovalCancelIgnoresLateYes(t *testing.T) {
	e, ch := start(t)
	e.Submit("/edit")
	ask := until(t, ch, func(ev Event) bool { return ev.Type == "confirm" })
	id := ask[len(ask)-1].RunID
	e.Submit("/read a.txt")
	e.Cancel()
	e.Cancel()
	e.Answer(id, true)
	if all := until(t, ch, ended); all[len(all)-1].State != "cancelled" {
		t.Fatalf("%+v", all)
	}
	all := until(t, ch, func(ev Event) bool { return ev.Type == "queue" && ev.Paused })
	if all[len(all)-1].Queued != 1 {
		t.Fatal("예약 보류 안 됨")
	}
	e.Submit("/resume")
	if all := until(t, ch, ended); all[len(all)-1].State != "success" {
		t.Fatalf("%+v", all)
	}
	e.Submit("/edit")
	ask = until(t, ch, func(ev Event) bool { return ev.Type == "confirm" })
	e.Answer(ask[len(ask)-1].RunID, true)
	e.Answer(ask[len(ask)-1].RunID, true)
	if all := until(t, ch, ended); all[len(all)-1].State != "success" {
		t.Fatalf("%+v", all)
	}
}
