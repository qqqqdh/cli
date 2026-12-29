package team

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type mailCursor struct {
	Offset int
	Hash   string
}

type teamMail struct {
	Version  int
	Items    []teamNote
	Cursors  map[string]mailCursor
	Warning  string
	Rejected int
}

type teamNote struct {
	ID                   int
	Kind, From, To, Body string
	Source               string `json:",omitempty"`
	ReplyTo              int    `json:",omitempty"`
	Created              int64
	Delivered            map[string]int64
	Ack, Resolved        int64
	Resolver, Reason     string
}

func newTeamMail() *teamMail {
	return &teamMail{Version: 1, Cursors: map[string]mailCursor{}}
}

func (n teamNote) open() bool { return n.Resolved == 0 && (n.Kind == "request" || n.Kind == "block") }
func (n teamNote) line() string {
	kind := n.Kind
	if n.ReplyTo != 0 {
		kind += fmt.Sprintf(" → #%d", n.ReplyTo)
	}
	if n.Resolved != 0 {
		kind += " 해결"
	} else if n.Ack != 0 {
		kind += " 확인"
	} else if n.open() {
		kind += " 미확인"
	}
	return fmt.Sprintf("#%d %s · %s → %s %s", n.ID, kind, n.From, n.To, mailText(n.Body))
}

func (m *teamMail) valid() bool {
	if m == nil {
		return true
	}
	if m.Version != 1 || len(m.Items) > 60 || m.Cursors == nil {
		return false
	}
	for i, n := range m.Items {
		if n.ID != i+1 || !recipient(n.To) || n.From != "user" && !slices.Contains(workers, n.From) || n.Delivered == nil {
			return false
		}
		switch n.Kind {
		case "notice":
		case "request", "block":
			if n.To == "all" || n.To == n.From || n.From == "user" {
				return false
			}
		case "reply":
			if n.ReplyTo < 1 || n.ReplyTo > i {
				return false
			}
			parent := m.Items[n.ReplyTo-1]
			if parent.To != n.From || parent.From != n.To {
				return false
			}
		default:
			return false
		}
		if n.Resolved != 0 && (n.Reason == "" || n.Resolver != n.From && n.Resolver != "user") {
			return false
		}
	}
	return true
}

func (m *teamMail) add(kind, from, to, body, source string, reply int) error {
	if !recipient(to) || strings.TrimSpace(body) == "" || !utf8.ValidString(body) || jscompat.Len(body) > 1400 {
		return errors.New("수신자 또는 본문 오류 (1~1400자)")
	}
	if len(m.Items) >= 60 {
		return errors.New("팀 메시지 60건 한도")
	}
	m.Items = append(m.Items, teamNote{ID: len(m.Items) + 1, Kind: kind, From: from, To: to, Body: mailText(body), Source: source, ReplyTo: reply, Created: time.Now().UnixMilli(), Delivered: map[string]int64{}})
	return nil
}

func (m *teamMail) request(id int) *teamNote {
	if m == nil || id < 1 || id > len(m.Items) || !m.Items[id-1].open() {
		return nil
	}
	return &m.Items[id-1]
}

func (m *teamMail) command(from, row string) error {
	op, args, _ := strings.Cut(strings.TrimSpace(row), " ")
	if strings.HasPrefix(op, "@") {
		return m.add("notice", from, op[1:], args, "", 0)
	}
	target, body, _ := strings.Cut(strings.TrimSpace(args), " ")
	bad := errors.New("잘못된 명령 또는 처리 권한 없음")
	if op == "!request" || op == "!block" {
		if target == from || target == "all" {
			return bad
		}
		return m.add(op[1:], from, target, body, "", 0)
	}
	id, err := strconv.Atoi(target)
	n := m.request(id)
	if err != nil || n == nil {
		return bad
	}
	if op == "!resolve" {
		if n.From != from || strings.TrimSpace(body) == "" || jscompat.Len(body) > 1400 {
			return bad
		}
		n.Resolver, n.Reason, n.Resolved = from, mailText(body), time.Now().UnixMilli()
		return nil
	}
	if n.To != from || n.Delivered[from] == 0 {
		return bad
	}
	switch op {
	case "!reply":
		if err := m.add("reply", from, n.From, body, "", id); err != nil {
			return err
		}
		n = &m.Items[id-1]
	case "!ack":
		if body != "" {
			return bad
		}
	default:
		return bad
	}
	if n.Ack == 0 {
		n.Ack = time.Now().UnixMilli()
	}
	return nil
}

func (m *teamMail) pending(name string) []teamNote {
	var list []teamNote
	if m == nil {
		return nil
	}
	for _, n := range m.Items {
		if n.open() && (name == "" || n.To == name || n.From == name) {
			list = append(list, n)
		}
	}
	priority := func(n teamNote) int {
		if n.Kind == "block" {
			return 0
		}
		if n.Ack == 0 {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(list, func(a, b teamNote) int { return priority(a) - priority(b) })
	return list
}

func (m *teamMail) summary(name string) string {
	list := m.pending(name)
	var lines []string
	for _, n := range list[:min(len(list), 8)] {
		lines = append(lines, jscompat.Cut(n.line(), 240))
	}
	if len(list) > len(lines) {
		lines = append(lines, fmt.Sprintf("+%d · 전체 목록 /team show", len(list)-len(lines)))
	}
	return strings.Join(lines, "\n")
}

func (r *Run) MailStatus() string {
	var lines []string
	if s := r.state.Mail.summary(""); s != "" {
		lines = append(lines, "미해결 요청", s)
	}
	if m := r.state.Mail; m != nil && m.Warning != "" {
		lines = append(lines, mailText(m.Warning))
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

func (m *teamMail) blockers() error {
	for _, n := range m.pending("") {
		if n.Kind == "block" {
			return fmt.Errorf("미해결 차단 · %s · /team resolve ID 번호 사유", n.line())
		}
	}
	return nil
}

func (r *Run) Resolve(ctx context.Context, id int, reason string) error {
	n := r.state.Mail.request(id)
	reason = strings.TrimSpace(reason)
	if n == nil || reason == "" || jscompat.Len(reason) > 1400 {
		return errors.New("/team resolve ID 미해결번호 사유 (1~1400자)")
	}
	reason = mailText(reason)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !r.opt.Confirm("사용자가 직접 해결 처리 · 코드 검증과 별개", n.line()+"\n"+reason) {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	n.Resolver, n.Reason, n.Resolved = "user", reason, time.Now().UnixMilli()
	r.reviewed, r.state.ReviewedTree = "", ""
	if r.Status() == "적용 대기" {
		return r.save("검토 보류")
	}
	return r.save("")
}

func (m *teamMail) collected(file string) bool {
	return slices.ContainsFunc(m.Items, func(n teamNote) bool { return n.Source == file })
}

func (m *teamMail) collect(root *os.Root, prefix string, final bool) (bool, error) {
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return false, err
	}
	changed := false
	for _, f := range files {
		name := f.Name()
		if !messageName.MatchString(name) || m.collected(name) {
			continue
		}
		raw, err := readMail(root, name)
		if err != nil {
			return false, err
		}
		var msg message
		if json.Unmarshal(raw, &msg) != nil {
			return false, errors.New("사용자 메시지 파일 오류")
		}
		if len(m.Items) >= 60 {
			continue
		}
		if err = m.add("notice", "user", msg.To, msg.Body, name, 0); err != nil {
			return false, err
		}
		changed = true
	}
	for _, name := range workers {
		dir, err := mailDir(root, name)
		if err != nil {
			return false, err
		}
		raw, err := readMail(dir, prefix+".outbox")
		dir.Close()
		if err != nil {
			return false, err
		}
		cur := m.Cursors[name]
		if cur.Offset < 0 || cur.Offset > len(raw) || cur.Offset > 0 && fmt.Sprintf("%x", sha256.Sum256(raw[:cur.Offset])) != cur.Hash {
			return false, fmt.Errorf("%s 발신함 변경 감지 · 기존 내용 복구 필요", name)
		}
		end := bytes.LastIndexByte(raw, '\n') + 1
		if final && end < len(raw) {
			return false, fmt.Errorf("%s 발신함 마지막 줄 개행 누락", name)
		}
		if end <= cur.Offset {
			continue
		}
		for line := range strings.Lines(string(raw[cur.Offset:end])) {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if err := m.command(name, line); err != nil {
				if strings.HasPrefix(strings.TrimSpace(line), "!block ") {
					return false, fmt.Errorf("%s 차단 등록 실패 · %w", name, err)
				}
				m.Rejected++
				m.Warning = fmt.Sprintf("%s · %v", name, err)
			}
		}
		m.Cursors[name] = mailCursor{end, fmt.Sprintf("%x", sha256.Sum256(raw[:end]))}
		changed = true
	}
	return changed, nil
}

func (m *teamMail) deliver(root *os.Root, prefix, name string) (bool, error) {
	var notes []teamNote
	for _, n := range m.Items {
		// The sender needs the assigned ID and acknowledgment to resolve its own request.
		if n.To == name || n.To == "all" || n.From == name && (n.Kind == "request" || n.Kind == "block") {
			notes = append(notes, n)
		}
	}
	if len(notes) == 0 {
		return false, nil
	}
	slices.Reverse(notes)
	// Keep open work visible when the inbox cannot hold the full history.
	slices.SortStableFunc(notes, func(a, b teamNote) int {
		if a.open() == b.open() {
			return 0
		}
		if a.open() {
			return -1
		}
		return 1
	})
	var buf bytes.Buffer
	var ids []int
	for _, n := range notes {
		line := n.line() + "\n"
		if buf.Len()+len(line) > mailLimit-100 {
			break
		}
		buf.WriteString(line)
		ids = append(ids, n.ID)
	}
	if len(ids) < len(notes) {
		fmt.Fprintf(&buf, "+%d 생략 · /team show ID\n", len(notes)-len(ids))
	}
	dir, err := mailDir(root, name)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	file := prefix + ".inbox"
	old, err := readMail(dir, file)
	if err != nil {
		return false, err
	}
	if !bytes.Equal(old, buf.Bytes()) {
		if err := publish(dir, file, buf.Bytes()); err != nil {
			return false, err
		}
	}
	changed := false
	for _, id := range ids {
		n := &m.Items[id-1]
		if (n.To == name || n.To == "all") && n.Delivered[name] == 0 {
			n.Delivered[name] = time.Now().UnixMilli()
			changed = true
		}
	}
	return changed, nil
}

// Caller holds r.mu. Commit inputs and cursors together before replacing inboxes.
func (r *Run) syncTeamMail(final bool) error {
	return r.updateMail(final, "", nil)
}

func (r *Run) updateMail(final bool, from string, rows []string) error {
	s := &r.state
	if s.Mail == nil {
		return nil
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	prefix := ".ollacode-" + filepath.Base(r.dir)
	next := *s.Mail
	next.Items = slices.Clone(next.Items)
	next.Cursors = maps.Clone(next.Cursors)
	changed, err := next.collect(root, prefix, final)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := next.command(from, row); err != nil {
			return fmt.Errorf("%s 팀 메시지: %w", from, err)
		}
		changed = true
	}
	if changed {
		prev, history := s.Mail, s.Messages
		for _, n := range next.Items[len(prev.Items):] {
			s.Messages = append(s.Messages, n.From+" → "+n.To+" "+n.Body)
		}
		s.Mail = &next
		if err := r.save(""); err != nil {
			s.Mail, s.Messages = prev, history
			return err
		}
	}
	var problems []error
	delivered := false
	for _, name := range workers {
		updated, err := s.Mail.deliver(root, prefix, name)
		if err != nil {
			problems = append(problems, err)
		}
		delivered = delivered || updated
	}
	if delivered {
		problems = append(problems, r.save(""))
	}
	return errors.Join(problems...)
}
