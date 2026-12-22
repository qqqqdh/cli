package config

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Call is one model call. A nil count means the provider did not report it.
type Call struct {
	Provider string   `json:"provider,omitempty"`
	Model    string   `json:"model,omitempty"`
	Input    *float64 `json:"input"`
	Output   *float64 `json:"output"`
	Cached   *float64 `json:"cached"`
}

// Task is one line of the usage log, in the field order 2.0.22 writes.
type Task struct {
	Limit   int64   `json:"limit"`
	Spent   float64 `json:"spent"`
	Pending float64 `json:"pending"`
	Start   int64   `json:"start"`
	Kind    string  `json:"kind"`
	Calls   []Call  `json:"calls"`
	Status  string  `json:"status"`
	Warned  bool    `json:"warned,omitempty"`
	MS      int64   `json:"ms"`
}

// ParseBudget accepts a non-negative integer or "off".
func ParseBudget(value string) (int64, error) {
	if value == "off" {
		return 0, nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 || n > 1<<53-1 {
		return 0, errors.New("/budget 양의 정수 | off")
	}
	return n, nil
}

type meterKey struct{}

// Meter counts the calls of one running task. It is safe for concurrent use.
type Meter struct {
	mu     sync.Mutex
	task   Task
	notify func(string)
}

// MeterFrom returns the meter of the surrounding Track call, or nil.
func MeterFrom(ctx context.Context) *Meter { m, _ := ctx.Value(meterKey{}).(*Meter); return m }

// Reserve holds an estimate until release runs, so parallel calls cannot exceed the budget.
func (m *Meter) Reserve(text string) (release func(), err error) {
	if m == nil || m.task.Limit == 0 {
		return func() {}, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	estimate := math.Ceil(float64(len(text))/3) + 256
	limit, predicted := float64(m.task.Limit), m.task.Spent+m.task.Pending+estimate
	if predicted > limit {
		return nil, fmt.Errorf("작업 예산 초과 예상 · %s / %d · /budget 으로 조정하세요.", plain(predicted), m.task.Limit)
	}
	if predicted >= limit*.8 && !m.task.Warned {
		m.task.Warned = true
		m.notify(fmt.Sprintf("작업 토큰 예산 80%% 이상 사용 예상 · %s / %d", plain(predicted), m.task.Limit))
	}
	m.task.Pending += estimate
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.task.Pending -= estimate
		})
	}, nil
}

// Add records the counts a provider returned.
func (m *Meter) Add(c Call) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.task.Calls = append(m.task.Calls, c)
	m.task.Spent += value(c.Input) + value(c.Output)
	if m.task.Limit > 0 && m.task.Spent >= float64(m.task.Limit) {
		m.notify("작업 예산 도달 · 다음 모델 호출을 중지합니다.")
	}
}

// ErrStopped marks a task that ended early without an error for the user.
var ErrStopped = errors.New("중단")

func (h Home) usageFile(cwd string) (string, error) {
	// Unlike ProjectKey, 2.0.22 does not lower the case of the path here.
	root, err := jscompat.Realpath(cwd)
	return filepath.Join(h.Dir(), "usage", digest([]byte(root))+".jsonl"), err
}

// Track runs a task and appends its usage. A failed append is reported through
// notify and never hides the result of run.
func (h Home) Track(ctx context.Context, cwd, kind string, limit int64, notify func(string), run func(context.Context) error) (Task, error) {
	if notify == nil {
		notify = func(string) {}
	}
	start := time.Now()
	m := &Meter{notify: notify, task: Task{Limit: limit, Start: start.UnixMilli(), Kind: kind, Calls: []Call{}, Status: "완료"}}
	status := "오류" // also what a panic leaves behind
	var task Task
	finish := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.task.Status, m.task.MS = status, time.Since(start).Milliseconds()
		task = m.task
		task.Calls = append([]Call{}, m.task.Calls...)
		if err := h.appendUsage(cwd, task); err != nil {
			notify("사용량 저장 실패 " + err.Error())
		}
	}
	defer func() { finish() }() // a no-op unless run panicked
	err := run(context.WithValue(ctx, meterKey{}, m))
	switch {
	case err == nil:
		status = "완료"
	case errors.Is(err, ErrStopped):
		status = "중단"
	case errors.Is(err, context.Canceled):
		status = "취소"
	}
	finish()
	finish = func() {}
	return task, err
}

func (h Home) appendUsage(cwd string, t Task) error {
	file, err := h.usageFile(cwd)
	if err != nil {
		return err
	}
	line, err := jscompat.From(t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line.Bytes(), '\n'))
	return errors.Join(err, f.Close())
}

// recentUsage reads at least count whole lines from the end; count 0 reads everything.
func recentUsage(file string, count int) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if count == 0 {
		return io.ReadAll(f)
	}
	pos, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	var parts [][]byte
	for lines := 0; pos > 0 && lines <= count; {
		chunk := make([]byte, min(65536, pos))
		pos -= int64(len(chunk))
		if _, err := f.ReadAt(chunk, pos); err != nil && err != io.EOF {
			return nil, err
		}
		lines += bytes.Count(chunk, []byte("\n"))
		parts = append([][]byte{chunk}, parts...)
	}
	data := bytes.Join(parts, nil)
	if pos > 0 {
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	return data, nil
}

var usageArg = regexp.MustCompile(`^(all|[1-9]\d*)$`)

// Usage renders "/usage [count|all|cost|audit]".
func (h Home) Usage(cwd, arg string) (string, error) {
	mode := arg
	switch arg {
	case "audit", "cost":
		arg = "all"
	case "":
		arg = "10"
	}
	if !usageArg.MatchString(arg) {
		return "", errors.New("/usage [개수|all]")
	}
	count := 0
	if arg != "all" {
		var err error
		if count, err = strconv.Atoi(arg); err != nil {
			return "", errors.New("/usage [개수|all]")
		}
	}
	file, err := h.usageFile(cwd)
	if err != nil {
		return "", err
	}
	data, err := recentUsage(file, count)
	if errors.Is(err, fs.ErrNotExist) {
		return "이 프로젝트의 기록이 없습니다.", nil
	}
	if err != nil {
		return "", err
	}
	var tasks []Task
	for line := range bytes.Lines(data) {
		var t Task
		if json.Unmarshal(line, &t) == nil && t.Start != 0 {
			tasks = append(tasks, t)
		}
	}
	if count > 0 && len(tasks) > count {
		tasks = tasks[len(tasks)-count:]
	}
	if mode == "audit" || mode == "cost" {
		prices := map[string]Rate{}
		if cfg, err := readObject(h.UserConfig()); err == nil {
			for _, key := range cfg.Get("pricesUSD").Keys() {
				var r Rate // a malformed rate stays unknown
				if cfg.Get("pricesUSD").Get(key).Decode(&r) == nil {
					prices[key] = r
				}
			}
		}
		if mode == "cost" {
			return Costs(tasks, prices), nil
		}
		out := make([]string, len(tasks))
		for i, t := range tasks {
			out[i] = audit(t, prices)
		}
		return strings.Join(out, "\n"), nil
	}
	var b strings.Builder
	var all []Call
	for _, t := range tasks {
		fmt.Fprintf(&b, "%s  %s · %s · %s초\n", localTime(t.Start), t.Kind, t.Status, jscompat.Fixed(float64(t.MS)/1000, 1))
		keys, groups := groupCalls(t.Calls)
		for _, key := range keys {
			fmt.Fprintf(&b, "  %s ×%d  %s\n", key, len(groups[key]), summary(groups[key]))
		}
		all = append(all, t.Calls...)
	}
	if len(tasks) == 0 {
		b.WriteByte('\n')
	}
	return b.String() + "합계 " + summary(all) + "\n캐시 집계 기준은 CLI별로 다름 · 실패한 호출은 누락될 수 있음 · — 미제공 · + 일부 누락", nil
}

func audit(t Task, prices map[string]Rate) string {
	missing, counted := 0, 0.0
	for _, c := range t.Calls {
		if c.Input == nil || c.Output == nil {
			missing++
		}
		counted += value(c.Input) + value(c.Output)
	}
	status := "기록 합계 일치"
	switch {
	case len(t.Calls) == 0:
		status = "호출 기록 없음"
	case t.Spent != counted:
		status = "합계 불일치"
	case missing > 0:
		status = fmt.Sprintf("측정 누락 %d건", missing)
	}
	return fmt.Sprintf("%s %s · %s · %s 토큰 · %s\n%s", localTime(t.Start), t.Kind, t.Status, plain(counted), status, Costs([]Task{t}, prices))
}

// Rate is a price in USD per million tokens.
type Rate struct{ Input, Output, Cached *float64 }

// Costs estimates the price of the recorded calls from the user's own rates.
func Costs(tasks []Task, prices map[string]Rate) string {
	type row struct{ input, output, usd, unknown, n float64 }
	var order []string
	rows := map[string]*row{}
	known := func(p *float64) bool { return p != nil && *p >= 0 }
	for _, t := range tasks {
		for _, c := range t.Calls {
			key := callKey(c)
			r := rows[key]
			if r == nil {
				r = &row{}
				rows[key] = r
				order = append(order, key)
			}
			r.n++
			r.input += value(c.Input)
			r.output += value(c.Output)
			rate, ok := prices[key]
			if !ok {
				rate = prices[c.Provider]
			}
			if !known(rate.Input) || !known(rate.Output) || !known(c.Input) || !known(c.Output) {
				r.unknown++
				continue
			}
			cached := value(c.Cached)
			if !known(rate.Cached) || cached < 0 || cached > *c.Input {
				cached = 0
			}
			r.usd += ((*c.Input-cached)**rate.Input + cached*value(rate.Cached) + *c.Output**rate.Output) / 1e6
		}
	}
	lines := make([]string, len(order))
	for i, key := range order {
		r := rows[key]
		amount := "금액 미산정"
		if r.unknown != r.n {
			amount = "약 $" + jscompat.Fixed(r.usd, 6)
		}
		if r.unknown > 0 {
			amount += " · 제외 " + plain(r.unknown) + "건"
		}
		lines[i] = fmt.Sprintf("%s ×%s · 입력 %s · 출력 %s · %s", key, plain(r.n), plain(r.input), plain(r.output), amount)
	}
	return strings.Join(lines, "\n") + "\n사용자 설정 USD/100만 토큰 기준 추정 · 구독료와 실제 청구 금액은 다를 수 있습니다."
}

func callKey(c Call) string {
	if c.Provider == "" || c.Model == "" {
		return c.Provider + c.Model
	}
	return c.Provider + "/" + c.Model
}

func groupCalls(calls []Call) (keys []string, groups map[string][]Call) {
	groups = map[string][]Call{}
	for _, c := range calls {
		key := callKey(c)
		if groups[key] == nil {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], c)
	}
	return keys, groups
}

func summary(calls []Call) string {
	total := func(pick func(Call) *float64) string {
		sum, known := 0.0, 0
		for _, c := range calls {
			if p := pick(c); p != nil {
				sum += *p
				known++
			}
		}
		if known == 0 {
			return "—"
		}
		if known < len(calls) {
			return grouped(sum) + "+"
		}
		return grouped(sum)
	}
	return "입력 " + total(func(c Call) *float64 { return c.Input }) + " · 출력 " + total(func(c Call) *float64 { return c.Output }) +
		" · 캐시 읽기 " + total(func(c Call) *float64 { return c.Cached })
}

func value(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func plain(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// grouped writes thousands separators like toLocaleString.
func grouped(x float64) string {
	s := strconv.FormatInt(int64(x), 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// localTime uses the ko-KR form; 2.0.22 followed the language of the system.
func localTime(ms int64) string {
	t := time.UnixMilli(ms)
	half := "오전"
	if t.Hour() >= 12 {
		half = "오후"
	}
	return t.Format("2006. 1. 2. ") + half + t.Format(" 3:04:05")
}
