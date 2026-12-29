package duo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Task is the work of one participant in one stage.
type Task struct {
	Prompt, Dir, Model string
	Role               string // architect or reviewer
	Access             provider.Access
	Timeout            time.Duration

	Mail           func([]string) error // optional team outbox, handled by the host
	Review         bool                 // ends with a verdict
	Observed       []string             // files whose final content must be reviewed
	AllowSatisfied bool                 // "nothing to change" is an acceptable verdict
	WantFiles      bool                 // the plan has to assign files
	Assigned       []string             // files the participant may edit; nil means no list was made
}

// Runner does the work and returns the report.
type Runner func(ctx context.Context, provider string, t Task) (string, error)

// Participants runs local models through Ollama and the others through their programs.
func Participants(c *provider.Client, cfg *jscompat.Value) Runner {
	return func(ctx context.Context, name string, t Task) (string, error) {
		if name == "ollama" {
			return Local(ctx, cfg, t)
		}
		r, err := c.Run(ctx, name, provider.Request{Prompt: t.Prompt, Model: t.Model, Dir: t.Dir, Access: t.Access, Timeout: t.Timeout})
		return r.Text, err
	}
}

// Options of a run. Progress may be nil; its error stops the run.
type Options struct {
	Dir      string
	Config   *jscompat.Value
	Run      Runner
	Progress func(stage string, finished int) error
}

// StageTimeout is the time limit of one stage from duoStageTimeoutMs, or five minutes.
func StageTimeout(cfg *jscompat.Value) time.Duration {
	if ms, ok := cfg.Get("duoStageTimeoutMs").Num(); ok && ms == float64(int(ms)) && ms > 0 && ms <= 3_600_000 {
		return time.Duration(ms) * time.Millisecond
	}
	return 5 * time.Minute
}

var (
	errTimeout = errors.New("단계 제한 시간이 지났습니다. duoStageTimeoutMs 설정을 확인하세요.")
	bullets    = regexp.MustCompile(`^[` + jscompat.Space + `>#-]+`)
	marks      = strings.NewReplacer("`", "", "*", "")
	// These match lower-case text.
	blocked  = regexp.MustCompile(`^duo_blocked\b|^duo_status:[` + jscompat.Space + `]*blocked\b`)
	finished = regexp.MustCompile(`^duo_status:[` + jscompat.Space + `]*ok$`)
	approved = regexp.MustCompile(`^verdict:[` + jscompat.Space + `]*(?:approved|(already_satisfied))$`)
)

type result struct {
	label, selector, text string
	access                provider.Access
}

type sprint struct {
	Options
	goal     string
	names    map[string]string // role → selector as the user wrote it
	workers  map[string]Participant
	assigned map[string][]string
	results  []result
}

// Run executes duo_plan (two read-only stages) or duo_sprint, which edits the files in
// Dir, and returns all reports. input has goal, architect and reviewer.
func Run(ctx context.Context, name string, input *jscompat.Value, o Options) (string, error) {
	if os.Getenv("OLLACODE_DUO_CHILD") == "1" {
		return "", errors.New("Duo 중첩 실행은 지원하지 않습니다.")
	}
	if name != "duo_plan" && name != "duo_sprint" {
		return "", errors.New("알 수 없는 Duo 도구: " + name)
	}
	var extra []string
	for _, k := range input.Keys() {
		if k != "goal" && k != "architect" && k != "reviewer" {
			extra = append(extra, k)
		}
	}
	if extra != nil {
		return "", errors.New("지원하지 않는 Duo 인수: " + strings.Join(extra, ", "))
	}
	goal := input.Get("goal")
	if goal.Kind() != jscompat.String || jscompat.Trim(goal.Text()) == "" || jscompat.Len(goal.Text()) > 24000 {
		return "", errors.New("goal에는 1~24000자의 작업 요청을 입력하세요.")
	}
	s := &sprint{Options: o, goal: goal.Text(), names: map[string]string{"architect": "antigravity", "reviewer": "codex"}, workers: map[string]Participant{}}
	for _, role := range []string{"architect", "reviewer"} {
		if v := input.Get(role); v.Kind() == jscompat.String {
			s.names[role] = v.Text()
		} else if v != nil {
			s.names[role] = "" // rejected below
		}
		var err error
		if s.workers[role], err = ParseRole(s.names[role]); err != nil {
			return "", err
		}
	}
	if s.names["architect"] == s.names["reviewer"] && s.workers["architect"].Provider != "ollama" {
		return "", errors.New("클라우드 역할에는 서로 다른 제공자 또는 모델을 지정하세요.")
	}
	if err := s.plan(ctx, name == "duo_sprint"); err != nil {
		return "", err
	}
	if name == "duo_sprint" {
		if err := s.implement(ctx); err != nil {
			return "", err
		}
	}
	reports := make([]string, len(s.results))
	for i, r := range s.results {
		reports[i] = "## " + r.label + " · " + r.selector + "\n\n" + r.text
	}
	return strings.Join(reports, "\n\n"), nil
}

func (s *sprint) plan(ctx context.Context, edit bool) error {
	if _, err := s.stage(ctx, "설계 및 분담", "Inspect relevant files without changing them. Design a minimal solution. Assign concrete tasks, paths and acceptance checks to the architect ("+
		s.names["architect"]+") and reviewer ("+s.names["reviewer"]+").", Task{Role: "architect", Access: provider.Read, AllowSatisfied: true}); err != nil {
		return err
	}
	// A local model has no sandbox of its own, so its edits are limited to a list.
	limit := edit && (s.workers["architect"].Provider == "ollama" || s.workers["reviewer"].Provider == "ollama")
	format := ""
	if limit && s.workers["reviewer"].Provider != "ollama" {
		format = "\nBefore the last status line output exactly one line DUO_FILES: {\"architect\":[\"relative/file\"],\"reviewer\":[\"other/file\"]} with the actual assigned paths. Use forward slashes; a trailing slash assigns a directory. An empty list means review only. Respect the user's division of work."
	}
	if _, err := s.stage(ctx, "계획 리뷰", "Inspect the project and critique the proposal without editing. Return the final plan, with a task and file list for each role and verification steps."+format,
		Task{Role: "reviewer", Access: provider.Read, AllowSatisfied: true}); err != nil {
		return err
	}
	var err error
	if limit {
		s.assigned, err = assignedFiles(s.results[1].text)
	}
	return err
}

func (s *sprint) implement(ctx context.Context) error {
	before, err := take(ctx, s.Dir, nil)
	if err != nil {
		return err
	}
	if _, err := s.stage(ctx, "담당 구현", "Implement only your assigned tasks from the reviewed plan. Preserve unrelated work. Run relevant checks and report changed files, checks and any blockers.",
		Task{Role: "architect", Access: provider.Edit, AllowSatisfied: true}); err != nil {
		return err
	}
	middle, err := s.look(ctx, before)
	if err != nil {
		return err
	}
	first, err := s.changedBy("architect", before, middle)
	if err != nil {
		return err
	}
	verified, err := s.stage(ctx, "교차 리뷰 및 보완", "Inspect the actual changes, review the first implementation, complete your assigned tasks and run the agreed checks. Report any blockers. Observed architect file changes: "+paths(first),
		Task{Role: "reviewer", Access: provider.Edit, Review: true, Observed: first, AllowSatisfied: len(first) == 0})
	if err != nil {
		return err
	}
	after, err := s.look(ctx, middle)
	if err != nil {
		return err
	}
	second, err := s.changedBy("reviewer", middle, after)
	if err != nil {
		return err
	}
	unchanged := len(changes(before, after)) == 0
	if len(second) > 0 {
		verified, err = s.stage(ctx, "최종 교차 리뷰", "Independently inspect the final files changed by the reviewer and verify the goal. Report concrete checks and unresolved issues. Changed paths: "+paths(second),
			Task{Role: "architect", Access: provider.Read, Review: true, Observed: slices.Concat(second, first), AllowSatisfied: unchanged})
		if err != nil {
			return err
		}
	}
	if unchanged && !verified {
		return errors.New("검증 불가: 작업 폴더의 변경이나 기존 상태가 요청을 충족한다는 검증 결과가 없습니다.")
	}
	return nil
}

// look reads the files again after a stage that may have edited them.
func (s *sprint) look(ctx context.Context, before snapshot) (snapshot, error) {
	files, err := take(ctx, s.Dir, before)
	if err != nil && context.Cause(ctx) == nil {
		err = fmt.Errorf("변경된 파일을 확인할 수 없습니다: %w%s", err, s.note(true))
	}
	return files, err
}

// note tells which stages are done and whether files may have been edited.
func (s *sprint) note(edited bool) string {
	var done []string
	for _, r := range s.results {
		done = append(done, r.label+" ("+r.selector+")")
		edited = edited || r.access == provider.Edit
	}
	note := ""
	if done != nil {
		note = "\n완료된 단계: " + strings.Join(done, ", ")
	}
	if edited {
		note += "\n작업 폴더에 부분 변경이 있을 수 있습니다. 다시 실행하기 전에 diff를 확인하세요."
	}
	return note
}

func paths(list []string) string {
	v, _ := jscompat.From(list)
	return string(v.Bytes())
}

// changedBy fails when a role touched a file that belongs to the other one.
func (s *sprint) changedBy(role string, before, after snapshot) ([]string, error) {
	files := changes(before, after)
	if s.assigned == nil {
		return files, nil
	}
	if other := slices.DeleteFunc(slices.Clone(files), func(f string) bool { return owns(s.assigned[role], f) }); len(other) > 0 {
		return nil, errors.New(role + " 담당 범위 밖의 변경이 있습니다. 작업 폴더의 diff를 확인하세요: " + strings.Join(other, ", "))
	}
	return files, nil
}

// stage asks one participant. satisfied means that nothing had to be changed.
func (s *sprint) stage(ctx context.Context, label, instruction string, t Task) (satisfied bool, err error) {
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	if s.Progress != nil {
		if err := s.Progress(label, len(s.results)); err != nil {
			return false, err
		}
	}
	worker, name := s.workers[t.Role], s.names[t.Role]
	parts := []string{"Goal: " + s.goal}
	for _, r := range s.results {
		parts = append(parts, r.label+" ("+r.selector+"):\n"+r.text)
	}
	parts = append(parts, "Your role is "+t.Role+" ("+name+"). Current stage: "+label+".", instruction)
	if worker.Provider == "antigravity" {
		parts = append(parts, "This is a headless session. Use native file tools such as view_file and write_to_file for all file work, including verification. Only run shell commands when the task requires them and permission is available. Otherwise hand shell checks to the partner in the report. Report any pending checks.")
	}
	if worker.Provider != "ollama" {
		if t.Review {
			parts = append(parts, "End with VERDICT: APPROVED, VERDICT: CHANGES_REQUESTED or VERDICT: UNVERIFIED. If the goal was already satisfied without changes, provide a line CHECK: <actual observation or test and its result> then VERDICT: ALREADY_SATISFIED.")
		} else {
			parts = append(parts, "End with DUO_STATUS: OK if the stage succeeded, or DUO_STATUS: BLOCKED if unable to complete the stage.")
		}
	}
	parts = append(parts, "Work only on the user goal. Do not delegate to other agents or Duo. Respond in the language of the goal.")
	t.Prompt, t.Dir, t.Model, t.Timeout = strings.Join(parts, "\n\n"), s.Dir, worker.Model, StageTimeout(s.Config)
	t.WantFiles = worker.Provider == "ollama" && len(s.results) < 2
	if s.assigned != nil {
		t.Assigned = s.assigned[t.Role]
	}
	timed, cancel := context.WithTimeoutCause(ctx, t.Timeout, errTimeout)
	defer cancel()
	text, err := s.Run(timed, worker.Provider, t)
	if cause := context.Cause(timed); cause != nil {
		err = cause
	}
	if err == nil {
		satisfied, err = judge(text, t.Review)
	}
	if err == nil {
		s.results = append(s.results, result{label, name, text, t.Access})
		return satisfied, nil
	}
	if cause := context.Cause(ctx); cause != nil {
		return false, cause
	}
	return false, fmt.Errorf("%s (%s) 실패: %w%s", label, name, err, s.note(t.Access == provider.Edit))
}

// judge accepts a report only when its last line says that the stage succeeded.
func judge(text string, review bool) (satisfied bool, err error) {
	last, checked := "", false
	for _, line := range newline.Split(jscompat.Trim(text), -1) {
		line = jscompat.LowerASCII(jscompat.Trim(marks.Replace(bullets.ReplaceAllString(line, ""))))
		if line == "" {
			continue
		}
		if blocked.MatchString(line) {
			return false, errors.New(text)
		}
		if rest, ok := strings.CutPrefix(line, "check:"); ok && jscompat.Trim(rest) != "" {
			checked = true
		}
		last = line
	}
	if !review {
		if !finished.MatchString(last) {
			return false, errors.New("완료 판정을 확인할 수 없습니다.\n" + text)
		}
		return false, nil
	}
	m := approved.FindStringSubmatch(last)
	if m == nil {
		return false, errors.New("완료 판정을 확인할 수 없습니다.\n" + text)
	}
	satisfied = m[1] != ""
	if satisfied && !checked {
		return false, errors.New("기존 상태를 확인한 검증 결과가 없습니다.")
	}
	return satisfied, nil
}
