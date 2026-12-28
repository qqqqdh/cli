package ui

import (
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/preview"
	"github.com/rivo/uniseg"
)

type fake struct {
	full                 bool
	submitted, answers   []string
	cancels, interrupted int
}

func (f *fake) Submit(t string) bool {
	if !f.full {
		f.submitted = append(f.submitted, t)
	}
	return !f.full
}
func (f *fake) Interrupt(string) { f.interrupted++ }
func (f *fake) Cancel()          { f.cancels++ }
func (f *fake) Answer(id string, ok bool) {
	f.answers = append(f.answers, id)
}

func sized(e Engine, w, h int) *Screen {
	s := NewScreen(e)
	s.Resize(w, h)
	return s
}

func BenchmarkLongPaste(b *testing.B) {
	s := sized(&fake{}, 156, 35)
	paste := strings.Repeat("가나다라마바사아자차\n", 1000) + "끝문장"
	b.ReportAllocs()
	for b.Loop() {
		s.Key("clear", "")
		s.Key("text", paste)
		s.View()
	}
}

func TestBoundsAndCursor(t *testing.T) {
	for _, w := range []int{36, 60, 100, 156} {
		s := sized(&fake{}, w, 21)
		s.Key("text", strings.Repeat("안녕🙂👩‍👩‍👧", 3000))
		for range 5 {
			s.Key("left", "")
		}
		rows, x, y := s.View()
		if len(rows) != 21 || y != 19 || x < 3 || x >= w {
			t.Fatal(w, len(rows), x, y)
		}
		for _, r := range rows {
			if uniseg.StringWidth(r.Text) >= w {
				t.Fatalf("넘침 %d %q", w, r.Text)
			}
		}
	}
}

func TestDraftSurvivesFullQueueAndResize(t *testing.T) {
	f := &fake{full: true}
	s := sized(f, 80, 24)
	long := strings.Repeat("가", 20000)
	s.Key("text", long)
	s.Key("enter", "")
	s.Resize(20, 5)
	s.Resize(100, 30)
	if string(s.draft) != long {
		t.Fatal("초안 유실", len(s.draft))
	}
	f.full = false
	s.Key("enter", "")
	if len(s.draft) != 0 || len(f.submitted) != 1 || f.submitted[0] != long {
		t.Fatal("전송 실패")
	}
}

func TestLateAndMissingEvents(t *testing.T) {
	s := sized(&fake{}, 80, 24)
	s.Apply(preview.Event{RunID: "a", Seq: 1, Type: "run:start", Kind: "stream"})
	s.Apply(preview.Event{RunID: "a", Seq: 2, Type: "text", Step: 1, Text: "하나"})
	s.Apply(preview.Event{RunID: "a", Seq: 4, Type: "text", Step: 3, Text: "셋"})
	s.Apply(preview.Event{RunID: "a", Seq: 5, Type: "run:end"})
	n := len(s.rows)
	s.Apply(preview.Event{RunID: "a", Seq: 6, Type: "rows", Rows: []preview.Row{{Text: "늦음"}}})
	if s.Missing != 1 || s.Late != 1 || len(s.rows) != n {
		t.Fatal(s.Missing, s.Late)
	}
}

func TestApprovalAnswersOnce(t *testing.T) {
	f := &fake{}
	s := sized(f, 80, 24)
	s.Apply(preview.Event{RunID: "a", Seq: 1, Type: "run:start", Kind: "approval"})
	s.Apply(preview.Event{RunID: "a", Seq: 2, Type: "confirm"})
	s.Key("text", "문장")
	s.Key("text", "y")
	s.Key("text", "y")
	if len(f.answers) != 1 || f.answers[0] != "a" || string(s.draft) != "y" {
		t.Fatal(f.answers, string(s.draft))
	}
}

func TestControlCharactersAreNotDrawn(t *testing.T) {
	s := sized(&fake{}, 80, 24)
	s.Apply(preview.Event{Type: "rows", Rows: []preview.Row{{Text: "a\tb\x1b[2J\x07\u009b"}}})
	if got := s.rows[len(s.rows)-1].Text; got != "a  b�[2J��" {
		t.Fatalf("%q", got)
	}
}

func TestReadingPositionHolds(t *testing.T) {
	s := sized(&fake{}, 80, 24)
	rows := make([]preview.Row, 7000)
	s.Apply(preview.Event{Type: "rows", Rows: rows})
	for range 5000 {
		s.Key("pgup", "")
	}
	s.Apply(preview.Event{Type: "rows", Rows: rows[:10]})
	if len(s.rows) != maxRows || s.offset != s.top() {
		t.Fatal(len(s.rows), s.offset, s.top())
	}
}
