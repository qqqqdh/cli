package duo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
	"github.com/qqqqdh/ollacode/internal/provider"
)

const (
	fileLimit    = 32 << 10
	contextLimit = 64_000 // UTF-16 units a stage may read
)

var (
	excluded = []string{".git", ".ollacode", "node_modules"}
	devices  = regexp.MustCompile(`^(?:con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)`)
	badName  = regexp.MustCompile(`[. ]$|[<>:"|?*\x00-\x1f]`)
	drive    = regexp.MustCompile(`^[a-zA-Z]:[/\\]`)
)

// Local does a stage with an Ollama model. The model only proposes text; this function
// reads and writes the files. A reviewer who edits is asked twice, so that the verdict
// is about the files as they were saved.
func Local(ctx context.Context, cfg *jscompat.Value, t Task) (string, error) {
	if !t.Review || t.Access != provider.Edit {
		text, _, err := localTurn(ctx, cfg, t)
		return text, err
	}
	var report string
	observed := slices.Clone(t.Observed)
	if len(t.Assigned) > 0 {
		edit := t
		edit.Review = false
		edit.Prompt += "\nImplementation substep: perform your assigned edits and return OK or BLOCKED. You will review the actual result after the files have been saved."
		text, written, err := localTurn(ctx, cfg, edit)
		if err != nil {
			return "", err
		}
		report, observed = text, append(observed, written...)
	}
	t.Access, t.Observed, t.AllowSatisfied = provider.Read, observed, len(observed) == 0
	t.Prompt += "\nReview substep: editing has ended. Independently inspect the actual final contents and return your verdict. Your implementation report:\n" + report
	verdict, _, err := localTurn(ctx, cfg, t)
	if err != nil || report == "" {
		return verdict, err
	}
	return report + "\n\n" + verdict, nil
}

func object(pairs ...any) *jscompat.Value {
	o := jscompat.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		_ = o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

func message(role, content string) *jscompat.Value { return object("role", role, "content", content) }

// workspace gives a model access to small text files below one folder. os.Root keeps
// every operation inside, even when a folder is replaced by a link in the meantime.
type workspace struct {
	dir  string
	root *os.Root
	seen map[string]string // content the model knows
	left int
}

// resolve checks a path and returns it relative to the workspace.
func (w *workspace) resolve(p *jscompat.Value) (string, error) {
	name := p.Text()
	if p.Kind() == jscompat.String && name == "." {
		return ".", nil
	}
	if p.Kind() != jscompat.String || name == "" || name[0] == '/' || runtime.GOOS == "windows" && (name[0] == '\\' || drive.MatchString(name)) {
		return "", errors.New("프로젝트 상대 경로가 필요합니다.")
	}
	at := ""
	for _, part := range strings.Split(strings.ReplaceAll(name, `\`, "/"), "/") {
		if part == "" || badName.MatchString(part) || slices.Contains(excluded, jscompat.Lower(part)) || devices.MatchString(jscompat.LowerASCII(part)) {
			return "", errors.New("지원하지 않는 작업 경로: " + name)
		}
		at = filepath.Join(at, part)
		info, err := w.root.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if jscompat.IsLink(filepath.Join(w.dir, at), info) {
			return "", errors.New("링크 경로는 사용할 수 없습니다: " + name)
		}
	}
	return at, nil
}

func (w *workspace) text(name string, info fs.FileInfo) (string, error) {
	tooBig := errors.New("32 KiB 이하의 텍스트 파일이 필요합니다.")
	if !info.Mode().IsRegular() || info.Size() > fileLimit {
		return "", tooBig
	}
	f, err := w.root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileLimit+1))
	switch {
	case err != nil:
		return "", err
	case len(data) > fileLimit: // grew since Lstat
		return "", tooBig
	case slices.Contains(data, 0):
		return "", errors.New("바이너리 파일입니다.")
	case !utf8.Valid(data):
		return "", errors.New("UTF-8 텍스트 파일이 아닙니다.")
	}
	return string(data), nil
}

func (w *workspace) list(name string) (string, error) {
	f, err := w.root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if slices.Contains(excluded, jscompat.Lower(e.Name())) {
			continue
		}
		if !e.IsDir() && !e.Type().IsRegular() {
			if info, err := e.Info(); err != nil || jscompat.IsLink(filepath.Join(w.dir, name, e.Name()), info) {
				continue
			}
		}
		if e.IsDir() {
			names = append(names, e.Name()+"/")
		} else {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	if len(names) > 200 {
		names = append(names[:200], "…")
	}
	return strings.Join(names, "\n"), nil
}

func (w *workspace) inspect(p *jscompat.Value) (string, error) {
	name, err := w.resolve(p)
	if err != nil {
		return "", err
	}
	info, err := w.root.Lstat(name)
	if err != nil {
		return "", err
	}
	var content string
	if info.IsDir() {
		content, err = w.list(name)
	} else {
		content, err = w.text(name, info)
	}
	if err != nil {
		return "", err
	}
	size := jscompat.Len(content)
	if size > w.left {
		return "", errors.New("이 단계의 파일 읽기 한도를 초과했습니다.")
	}
	w.left -= size
	if !info.IsDir() {
		w.seen[name] = content
	}
	return content, nil
}

// observe reads files for the model. unreadable is set when one exists but was not read.
func (w *workspace) observe(list []*jscompat.Value) (text string, unreadable bool) {
	rows := make([]*jscompat.Value, len(list))
	for i, p := range list {
		content, err := w.inspect(p)
		if err == nil {
			rows[i] = object("path", p, "content", content)
			continue
		}
		code := err.Error()
		var system syscall.Errno
		if errors.Is(err, fs.ErrNotExist) {
			code = "ENOENT"
		} else if errors.Is(err, syscall.ENOTDIR) {
			code = "ENOTDIR"
		} else if errors.Is(err, fs.ErrPermission) {
			code = "EACCES"
		} else if errors.As(err, &system) { // the full message contains absolute paths
			code = system.Error()
		}
		unreadable = unreadable || code != "ENOENT"
		rows[i] = object("path", p, "error", code)
	}
	return "Actual workspace observations:\n" + string(jscompat.NewArray(rows...).Bytes()), unreadable
}

// write saves one file. Replacing needs a file the model has read and nobody changed since.
func (w *workspace) write(ctx context.Context, p, content *jscompat.Value) (changed bool, err error) {
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	text := content.Text()
	if content.Kind() != jscompat.String || len(text) > fileLimit {
		return false, errors.New("지원하지 않는 파일 내용입니다.")
	}
	name, err := w.resolve(p)
	if err != nil {
		return false, err
	}
	info, err := w.root.Lstat(name)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	known, seen := w.seen[name]
	if exists && seen {
		now, err := w.text(name, info)
		if err != nil {
			return false, err
		}
		seen = now == known
	}
	if exists != seen {
		return false, errors.New("기존 파일을 다시 확인해야 합니다: " + p.Text())
	}
	if exists && known == text {
		return false, nil
	}
	dir := filepath.Dir(name)
	if err := w.root.MkdirAll(dir, 0o777); err != nil {
		return false, fmt.Errorf("상위 폴더를 만들 수 없습니다: %s: %w", p.Text(), err)
	}
	target, mode := name, fs.FileMode(0o666)
	if exists {
		target, mode = filepath.Join(dir, ".duo-"+atomicfile.UUID()+".tmp"), info.Mode().Perm()
	}
	f, err := w.root.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Close()); err == nil {
		err = context.Cause(ctx)
	}
	if err == nil && exists {
		err = atomicfile.Retry(func() error { return w.root.Rename(target, name) })
	}
	if err == nil {
		return true, nil
	}
	// After Close someone else may own the new path, so only the private temporary file is removed.
	if !exists {
		return false, fmt.Errorf("%w (새 파일이 일부만 쓰인 채 남아 있을 수 있습니다: %s)", err, p.Text())
	}
	if rm := w.root.Remove(target); rm != nil && !errors.Is(rm, fs.ErrNotExist) {
		return false, fmt.Errorf("%w (임시 파일이 남아 있을 수 있습니다: %s)", err, filepath.ToSlash(target))
	}
	return false, err
}

func localTurn(ctx context.Context, cfg *jscompat.Value, t Task) (report string, written []string, err error) {
	dir, err := jscompat.Realpath(t.Dir)
	if err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	w := &workspace{dir, root, map[string]string{}, contextLimit}
	edit := t.Access == provider.Edit

	statuses := []string{"OK"}
	if t.Review {
		statuses = []string{"APPROVED", "CHANGES_REQUESTED", "UNVERIFIED"}
		if t.AllowSatisfied {
			statuses = append(statuses, "ALREADY_SATISFIED")
		}
	}
	text := object("type", "string")
	texts := object("type", "array", "items", text)
	fields := object("status", object("type", "string", "enum", append([]string{"INSPECT", "BLOCKED"}, statuses...)), "report", text, "paths", texts)
	if edit {
		name := text
		if len(t.Assigned) > 0 && !slices.ContainsFunc(t.Assigned, func(p string) bool { return strings.HasSuffix(p, "/") }) {
			name = object("type", "string", "enum", t.Assigned)
		}
		_ = fields.Set("writes", object("type", "array", "items", object("type", "object", "properties", object("path", name, "content", text), "required", []string{"path", "content"})))
	}
	if t.Mail != nil {
		_ = fields.Set("messages", texts)
	}
	if t.WantFiles {
		for _, role := range []string{"architect", "reviewer"} {
			_ = fields.Set(role+"Files", object("type", "array", "items", text, "description", "Relative paths the "+role+" must create or edit."))
		}
	}
	schema := object("type", "object", "properties", fields, "required", fields.Keys(), "additionalProperties", false)

	phase, ending := "Read-only phase. Do not propose writes.", "Return OK for a completed stage, BLOCKED if unable to complete it. Describe your contribution briefly in report."
	if edit {
		phase = "Implement your own assigned files NOW using writes: [{path,content}] with the complete exact UTF-8 text. Inspect existing files before replacing. An empty writes array makes no changes."
	}
	if t.Review {
		ending = "Decide from the workspace observations now on disk. APPROVED means the requested work passes your checks. CHANGES_REQUESTED means a specific defect remains: identify the affected file and the failed check. UNVERIFIED means you lack evidence. In report give the checks, observed values and outstanding issues. If offered, ALREADY_SATISFIED requires an actual CHECK: line and no edits."
	}
	messages := []*jscompat.Value{message("system", strings.Join([]string{
		"You are the named participant in a real coding sprint. Return one JSON object following the schema.",
		"INSPECT with paths reads project files or directories, then you can answer again. Only the supplied file observations are evidence.",
		phase, ending, "Do not claim to run shell commands or tests. Report any required check that you could not perform."}, "\n")), message("user", t.Prompt)}

	first := []*jscompat.Value{jscompat.NewString(".")}
	names := []string{"."}
	for _, p := range t.Observed {
		if !slices.Contains(names, p) {
			names, first = append(names, p), append(first, jscompat.NewString(p))
		}
	}
	observations, unreadable := w.observe(first[:min(33, len(first))])
	if t.Review && (len(first) > 33 || unreadable) {
		return "", nil, errors.New("최종 변경 파일 전체를 읽어 검증할 수 없습니다.")
	}
	observations += "\nYour active role is " + t.Role + "."
	if t.WantFiles {
		observations += " PLAN ONLY. No files have been changed. In future tense explain what each participant will do. Fill architectFiles and reviewerFiles with their separate assigned relative paths from the goal."
	}
	if edit && t.Assigned != nil {
		observations += " Only implement the files assigned to YOU: " + paths(t.Assigned) + ". Leave the other role's work to them."
	}
	messages = append(messages, message("user", observations))

	client := ollama.New(cfg.Get("ollamaHost").Text())
	for range 8 {
		raw, err := ask(ctx, client, ollama.Request{Model: t.Model, Messages: messages, Format: schema, Whole: true, KeepAlive: cfg.Get("keepAlive"),
			Options: object("temperature", 0, "num_ctx", cfg.Get("numCtx"))})
		if err != nil {
			return "", nil, err
		}
		answer, err := jscompat.Parse([]byte(raw))
		if err != nil || answer.Kind() != jscompat.Object {
			return "", nil, errors.New("Ollama가 정해진 형식(JSON)으로 답하지 않았습니다.")
		}
		status, list, writes := answer.Get("status").Text(), answer.Get("paths").Items(), answer.Get("writes").Items()
		if k := answer.Get("writes").Kind(); k != jscompat.Null && k != jscompat.Array || len(writes) > 32 || len(writes) > 0 && !edit {
			return "", nil, errors.New("허용되지 않은 파일 변경입니다.")
		}
		if status == "INSPECT" {
			if len(writes) > 0 || len(list) == 0 || len(list) > 32 {
				return "", nil, errors.New("Ollama의 파일 조회 요청이 잘못되었습니다.")
			}
			observations, _ := w.observe(list)
			messages = append(messages, message("assistant", raw), message("user", observations))
			continue
		}
		said := answer.Get("report")
		var rows []string
		if t.Mail != nil && (status == "OK" || status == "BLOCKED") {
			out := answer.Get("messages")
			if out.Kind() != jscompat.Array || len(out.Items()) > 60 {
				return "", nil, errors.New("팀 메시지 형식 오류")
			}
			for _, item := range out.Items() {
				if item.Kind() != jscompat.String || strings.ContainsAny(item.Text(), "\r\n") {
					return "", nil, errors.New("팀 메시지는 한 줄씩 입력하세요.")
				}
				rows = append(rows, item.Text())
			}
			if status == "BLOCKED" && len(rows) > 0 && len(writes) == 0 {
				if err := t.Mail(rows); err != nil {
					return "", nil, err
				}
			}
		}
		if !slices.Contains(statuses, status) || said.Kind() != jscompat.String || jscompat.Trim(said.Text()) == "" {
			if said.Truthy() {
				return "", nil, errors.New(said.Text())
			}
			return "", nil, errors.New("Ollama가 단계를 완료하지 못했습니다.")
		}
		if t.Assigned != nil && slices.ContainsFunc(writes, func(x *jscompat.Value) bool {
			return x.Get("path").Kind() != jscompat.String || !owns(t.Assigned, x.Get("path").Text())
		}) {
			return "", nil, errors.New("담당 파일 범위를 벗어난 편집입니다.")
		}
		if t.Mail != nil {
			for _, x := range writes {
				name := strings.ToLower(strings.ReplaceAll(x.Get("path").Text(), "\\", "/"))
				if strings.HasPrefix(name, ".ollacode-") && (strings.HasSuffix(name, ".inbox") || strings.HasSuffix(name, ".outbox")) {
					return "", nil, errors.New("팀 우편함은 직접 편집할 수 없습니다.")
				}
			}
		}
		written = []string{}
		for _, x := range writes {
			changed, err := w.write(ctx, x.Get("path"), x.Get("content"))
			if err != nil {
				return "", nil, err
			}
			if changed {
				written = append(written, x.Get("path").Text())
			}
		}
		if len(rows) > 0 {
			if err := t.Mail(rows); err != nil {
				return "", nil, err
			}
		}
		report = jscompat.Trim(said.Text())
		if t.WantFiles {
			files := object()
			for _, role := range []string{"architect", "reviewer"} {
				if v := answer.Get(role + "Files"); v != nil {
					_ = files.Set(role, v)
				}
			}
			report = "Plan (read-only, no files edited):\n" + report + "\nDUO_FILES: " + string(files.Bytes())
		} else if edit {
			report += "\nFiles written: " + paths(written)
		}
		if t.Review {
			return report + "\nVERDICT: " + status, written, nil
		}
		return report + "\nDUO_STATUS: " + status, written, nil
	}
	return "", nil, errors.New("Ollama가 파일 조회 횟수 내에 작업 결과를 반환하지 않았습니다.")
}

func ask(ctx context.Context, c *ollama.Client, r ollama.Request) (string, error) {
	var last *jscompat.Value
	for v, err := range c.Chat(ctx, r) {
		var failure *ollama.Error
		if errors.As(err, &failure) && failure.Status != 0 {
			return "", fmt.Errorf("Ollama %s HTTP %d: %s", r.Model, failure.Status, jscompat.Cut(failure.Body, 500))
		}
		if err != nil && last == nil {
			return "", err
		}
		if err == nil {
			last = v
		}
	}
	if !last.Get("done").Truthy() || last.Get("done_reason").Text() == "length" {
		return "", errors.New("Ollama의 단계 응답이 끝나지 않았습니다.")
	}
	return last.Get("message").Get("content").Text(), nil
}
