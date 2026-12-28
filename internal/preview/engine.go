// Package preview owns the conversation and tool state behind the preview screen.
// Streams are simulated; read_file and the approval probe are the real 0.5 core calls.
package preview

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/coreclient"
)

const (
	Steps    = 50
	interval = 40 * time.Millisecond
	maxQueue = 8
)

type Row struct{ Color, Text string }

// Event is what the screen receives. Seq counts from 1 within a run; RunID is
// empty for conversation notices that do not belong to a run.
type Event struct {
	RunID  string
	Seq    int
	Type   string // rows, text, run:start, run:end, confirm, open, queue
	Kind   string // stream, read, approval
	Rows   []Row
	Text   string
	Step   int
	State  string
	Queued int
	Paused bool
	At     time.Time
}

type job struct {
	id, kind string
	seq      int
	cancel   context.CancelFunc
	answer   func(bool)
}

type Engine struct {
	// WaitFrame is set before replay starts to pace simulated output by terminal acknowledgements.
	WaitFrame func(context.Context, int)
	cwd       string
	client    *coreclient.Client
	stop      context.CancelFunc
	ctx       context.Context
	trace     func(Event)

	mu     sync.Mutex
	active *job
	count  int
	queue  []string
	paused bool

	outMu  sync.Mutex
	out    []Event
	signal chan struct{}
}

// New starts the core. onCore and onEmit, when set, observe the raw core
// notifications and every event at the moment it is created.
func New(cwd, version string, onCore func(coreclient.Event), onEmit func(Event)) (*Engine, error) {
	ctx, stop := context.WithCancel(context.Background())
	e := &Engine{cwd: cwd, ctx: ctx, stop: stop, trace: onEmit, signal: make(chan struct{}, 1)}
	e.client = &coreclient.Client{OnEvent: onCore, OnConfirm: e.confirm}
	if err := coreclient.InProcess(ctx, version, true, e.client); err != nil {
		stop()
		return nil, err
	}
	return e, nil
}

func (e *Engine) Close() { e.stop(); e.client.Close() }

// Forward delivers events in order until the engine closes. The queue is
// unbounded, so a slow screen delays events but never drops them.
func (e *Engine) Forward(deliver func(Event)) {
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-e.signal:
		}
		e.outMu.Lock()
		batch := e.out
		e.out = nil
		e.outMu.Unlock()
		for _, ev := range batch {
			deliver(ev)
		}
	}
}

func (e *Engine) emit(j *job, ev Event) { // e.mu held: order of emission is order of state change
	if j != nil {
		j.seq++
		ev.RunID, ev.Seq, ev.Kind = j.id, j.seq, j.kind
	}
	ev.At = time.Now()
	if e.trace != nil {
		e.trace(ev)
	}
	e.outMu.Lock()
	e.out = append(e.out, ev)
	e.outMu.Unlock()
	select {
	case e.signal <- struct{}{}:
	default:
	}
}

func (e *Engine) rows(j *job, color string, lines ...string) {
	rows := make([]Row, len(lines))
	for i, l := range lines {
		rows[i] = Row{color, l}
	}
	e.emit(j, Event{Type: "rows", Rows: rows})
}

func (e *Engine) queueChanged() {
	e.emit(nil, Event{Type: "queue", Queued: len(e.queue), Paused: e.paused})
}

// Submit runs text, or queues it behind the active run. It reports false when
// the queue is full, so the screen can keep the draft.
func (e *Engine) Submit(text string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != nil {
		if len(e.queue) >= maxQueue {
			return false
		}
		e.queue = append(e.queue, text)
		e.queueChanged()
		return true
	}
	if text == "/resume" && len(e.queue) > 0 {
		e.paused = false
		e.nextQueued()
		return true
	}
	e.start(text)
	return true
}

// Interrupt replaces the active run with text.
func (e *Engine) Interrupt(text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil && text == "/resume" && len(e.queue) > 0 {
		e.paused = false
		e.nextQueued()
		return
	}
	e.end(e.active, "cancelled")
	e.start(text)
}

// Cancel stops the active run and holds the queue. Repeating it does nothing.
func (e *Engine) Cancel() {
	e.mu.Lock()
	defer e.mu.Unlock()
	j := e.active
	if j == nil {
		return
	}
	e.paused = len(e.queue) > 0
	if j.kind == "approval" {
		e.rows(j, "yellow", "  승인 취소")
	} else {
		e.rows(j, "yellow", "  중단됨")
	}
	e.end(j, "cancelled")
	e.queueChanged()
}

// Answer passes a decision to the core once. Later answers are ignored.
func (e *Engine) Answer(runID string, allow bool) {
	e.mu.Lock()
	j := e.active
	if j == nil || j.id != runID || j.answer == nil {
		e.mu.Unlock()
		return
	}
	answer := j.answer
	j.answer = nil
	e.mu.Unlock()
	go answer(allow)
}

func (e *Engine) end(j *job, state string) {
	if j == nil || e.active != j {
		return
	}
	e.active = nil
	j.answer = nil
	j.cancel()
	if j.kind != "stream" && state == "cancelled" {
		go e.client.Cancel(j.id)
	}
	e.emit(j, Event{Type: "run:end", State: state})
}

// finish ends a run on its own and moves on to the queue.
func (e *Engine) finish(j *job, state, color string, lines ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active != j {
		return // cancelled while the result was on its way
	}
	if len(lines) > 0 {
		e.rows(j, color, lines...)
	}
	e.end(j, state)
	if len(e.queue) > 0 && !e.paused {
		e.nextQueued()
	}
}

func (e *Engine) nextQueued() {
	text := e.queue[0]
	e.queue = e.queue[1:]
	e.start(text)
	if e.active == nil && len(e.queue) > 0 {
		e.paused = true // a menu is open; do not run past it
	}
	e.queueChanged()
}

func (e *Engine) start(text string) {
	e.rows(nil, "white", " ❯ "+strings.ReplaceAll(text, "\n", " ↵ "))
	name, arg, _ := strings.Cut(text, " ")
	switch {
	case text == "/history":
		lines := make([]string, 6000)
		for i := range lines {
			lines[i] = fmt.Sprintf("  기록 %04d   패키지 검사 · 파일 %04d.go", i+1, i+1)
		}
		e.rows(nil, "gray", lines...)
	case text == "/model" || text == "/diff":
		e.emit(nil, Event{Type: "open", Text: text[1:]})
	case text == "/edit":
		j, ctx := e.begin("approval")
		go e.approval(ctx, j)
	case name == "/read" && arg != "":
		j, ctx := e.begin("read")
		go e.read(ctx, j, strings.TrimSpace(arg))
	default:
		j, ctx := e.begin("stream")
		go e.stream(ctx, j)
	}
}

func (e *Engine) begin(kind string) (*job, context.Context) {
	ctx, cancel := context.WithCancel(e.ctx)
	e.count++
	j := &job{id: fmt.Sprintf("run-%d", e.count), kind: kind, cancel: cancel}
	e.active = j
	e.emit(j, Event{Type: "run:start"})
	return j, ctx
}

func (e *Engine) stream(ctx context.Context, j *job) {
	next := time.Now()
	for step := 1; step <= Steps; step++ {
		// Anchored to the run clock, not to how fast the screen draws.
		next = next.Add(interval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		e.mu.Lock()
		if e.active != j {
			e.mu.Unlock()
			return
		}
		e.emit(j, Event{Type: "text", Step: step, Text: parts[step-1]})
		e.mu.Unlock()
		if e.WaitFrame != nil {
			e.WaitFrame(ctx, step)
			next = time.Now()
		}
	}
	e.finish(j, "success", "green", "  작업 완료 · 50/50")
}

func (e *Engine) read(ctx context.Context, j *job, path string) {
	plan, err := e.client.Plan(j.id, e.cwd, "read_file", map[string]any{"path": path, "limit": 200})
	if err == nil && plan.Decision != "allow" {
		e.finish(j, "error", "red", "  read_file  "+path, "  거부  "+plan.Reason)
		return
	}
	text := ""
	if err == nil {
		text, err = e.client.Run(plan.PlanID)
	}
	if err != nil {
		e.finish(j, "error", "red", "  read_file  "+path, "  오류  "+err.Error())
		return
	}
	lines := []string{"  read_file  " + path}
	for l := range strings.SplitSeq(text, "\n") {
		lines = append(lines, "  "+l)
	}
	e.finish(j, "success", "gray", lines...)
}

func (e *Engine) approval(ctx context.Context, j *job) {
	plan, err := e.client.Plan(j.id, e.cwd, "approval_probe", map[string]any{"label": "src/calc.js"})
	if err == nil {
		_, err = e.client.Run(plan.PlanID)
	}
	switch {
	case err == nil:
		e.finish(j, "success", "green", "  승인 완료 · 모의 편집 1건")
	case coreclient.Denied(err):
		e.finish(j, "denied", "yellow", "  편집 거절")
	default:
		e.finish(j, "error", "red", "  오류  "+err.Error())
	}
}

func (e *Engine) confirm(q coreclient.Confirm, answer func(bool)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil || e.active.id != q.RunID {
		go answer(false)
		return
	}
	e.active.answer = answer
	e.emit(e.active, Event{Type: "confirm", Text: q.Preview})
}

var parts = [Steps]string{"파일 목록을 ", "확인하고 ", "변경 범위를 ", "정리했", "습니다.",
	"입력값과 ", "예외 처리를 ", "세 작업으로 ", "나눠 ", "검사합니다.",
	"Claude  · ", "함수의 ", "입력 계약과 ", "변경 범위 ", "확인",
	"Codex   · ", "분모가 0인 ", "경우의 ", "예외 처리 ", "검토",
	"AGY     · ", "회귀 테스트 ", "추가 및 ", "결과 ", "수집",
	"테스트  · ", "정수와 ", "소수 입력 ", "모두 ", "통과",
	"테스트  · ", "분모가 0이면 ", "null을 ", "반환하는지 ", "확인",
	"통합    · ", "세 작업의 ", "차이를 ", "한 번에 ", "비교",
	"검토    · ", "파일별 ", "변경 범위가 ", "계획과 ", "일치",
	"요약    · ", "모의 응답 ", "50개 조각 ", "재생 ", "완료"}
