package team

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/session"
)

var (
	teamID      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{3}$`)
	messageName = regexp.MustCompile(`^message-[0-9a-f-]{36}$`)
	control     = regexp.MustCompile(`[\x00-\x1f]`)
)

type message struct {
	To   string `json:"to"`
	Body string `json:"body"`
}

func recipient(name string) bool { return name == "all" || slices.Contains(workers, name) }

func mailText(s string) string {
	return jscompat.Cut(control.ReplaceAllString(jscompat.StripVT(session.Mask(s)), " "), 1400)
}

// Post publishes a user note only after checking the project's active team.
func Post(home config.Home, cwd, id, to, body string) (string, error) {
	if !teamID.MatchString(id) || !recipient(to) || jscompat.Trim(body) == "" {
		return "", errors.New("mail 팀ID claude|codex|antigravity|all 메시지")
	}
	base, err := home.Storage(cwd, "teams")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir, err := mailDir(root, id)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	raw, err := dir.ReadFile("state.json")
	if err != nil {
		return "", err
	}
	var state struct {
		Status string    `json:"status"`
		Mail   *teamMail `json:"mail"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return "", err
	}
	if !state.Mail.valid() {
		return "", errors.New("지원하지 않는 팀 통신 형식")
	}
	if state.Mail != nil && (jscompat.Len(body) > 1400 || len(state.Mail.Items) >= 60) {
		return "", errors.New("팀 메시지 한도 · 본문 1400자, 총 60건")
	}
	if state.Status != "작업 중" {
		return "", errors.New("진행 중인 팀이 아닙니다.")
	}
	data, err := json.Marshal(message{to, mailText(body)})
	if err != nil {
		return "", err
	}
	if err := publish(dir, "message-"+atomicfile.UUID(), data); err != nil {
		return "", err
	}
	if state.Mail != nil {
		return "팀 우편함에 등록 · 전달 여부는 /team monitor " + id + " 에서 확인하세요.", nil
	}
	return "팀 우편함에 등록 · 읽음 여부는 모델별로 다릅니다.", nil
}

func mailDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || jscompat.IsLink(filepath.Join(root.Name(), name), info) {
		return nil, errors.New("작업 폴더 링크 거부")
	}
	return root.OpenRoot(name)
}

// The inbox and staging file stay under the same opened worktree.
func publish(dir *os.Root, name string, data []byte) error {
	tmp := name + "." + atomicfile.UUID()
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = atomicfile.Retry(func() error { return dir.Rename(tmp, name) })
	}
	if err != nil {
		_ = dir.Remove(tmp)
	}
	return err
}

const mailLimit = 32 << 10

// Inboxes accumulate up to 60 messages of 1400 UTF-16 units plus headers.
const inboxLimit = 256 << 10
const messageLimit = 60

const mailErrorPrefix = "메시지 오류 · "

func readMail(dir *os.Root, name string) ([]byte, error) {
	// Invalid inputs can be skipped, but treating an unsafe inbox as empty
	// would replace its entire history on the next delivery.
	limit := int64(mailLimit)
	rejected := errors.New("우편함 파일 확인 필요 · 32KiB 이내 일반 파일만 허용")
	if strings.HasSuffix(name, ".inbox") {
		limit = inboxLimit
		rejected = fmt.Errorf("수신함 크기 초과 또는 확인 실패 · %s", name)
	}
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, rejected
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, actual) {
		return nil, rejected
	}
	n, err := permission.FileLinks(f)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, rejected
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(data)) > limit || int64(len(data)) != info.Size() {
		return nil, rejected
	}
	return data, err
}

// RunMailbox owns the polling loop. Cancellation drains the outboxes one last time.
func RunMailbox(ctx context.Context, dir, id string, report func(string)) ([]string, error) {
	var m mailbox
	return m.run(ctx, dir, id, report)
}

func (m *mailbox) run(ctx context.Context, dir, id string, report func(string)) ([]string, error) {
	if !teamID.MatchString(id) {
		return nil, errors.New("잘못된 팀 ID")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	m.root, m.prefix, m.report = root, ".ollacode-"+id, report
	if m.seen == nil {
		m.seen = map[string]bool{}
	}
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if m.syncTeam != nil {
				return nil, m.syncTeam(true)
			}
			err := m.sync()
			return m.history, err
		case <-tick.C:
			if err := m.sync(); err != nil {
				report(mailErrorPrefix + err.Error())
			}
		}
	}
}

type mailbox struct {
	syncTeam func(bool) error
	root     *os.Root
	prefix   string
	seen     map[string]bool
	pending  map[string]bool
	history  []string
	report   func(string)
}

func (m *mailbox) sync() error {
	if m.syncTeam != nil {
		return m.syncTeam(false)
	}
	entries, err := fs.ReadDir(m.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if !messageName.MatchString(name) || m.seen[name] {
			continue
		}
		raw, err := readMail(m.root, name)
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			continue
		}
		var msg message
		if err := json.Unmarshal(raw, &msg); err != nil {
			return err
		}
		if err := m.deliver(name, "user", msg.To, msg.Body); err != nil {
			return err
		}
	}
	for _, name := range workers {
		dir, err := mailDir(m.root, name)
		if err != nil {
			return err
		}
		raw, err := readMail(dir, m.prefix+".outbox")
		dir.Close()
		if err != nil {
			return err
		}
		for row := range strings.SplitSeq(string(raw), "\n") {
			row = strings.TrimSuffix(row, "\r")
			target, body, ok := strings.Cut(row, " ")
			if !ok || !strings.HasPrefix(target, "@") || strings.ContainsAny(body, "\r\u2028\u2029") {
				continue
			}
			if err := m.deliver(fmt.Sprintf("%x", sha256.Sum256([]byte(name+row))), name, target[1:], body); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *mailbox) deliver(key, from, to, body string) error {
	if m.seen[key] || !recipient(to) || body == "" || len(m.history) >= messageLimit {
		return nil
	}
	// A partial broadcast owns one slot, even when a new Post is polled
	// first. Rebuild reservations from persisted per-recipient receipts.
	if m.pending == nil {
		m.pending = make(map[string]bool)
		for receipt, sent := range m.seen {
			if id, _, ok := strings.Cut(receipt, "\x00"); ok && sent && !m.seen[id] {
				m.pending[id] = true
			}
		}
	}
	if !m.pending[key] && len(m.history)+len(m.pending) >= messageLimit {
		return nil
	}
	line := from + " → " + to + " " + mailText(body)
	for _, name := range workers {
		// A retry after a partial broadcast must skip the completed recipients.
		receipt := key + "\x00" + name
		if (to != "all" && name != to) || m.seen[receipt] {
			continue
		}
		dir, err := mailDir(m.root, name)
		if err != nil {
			return err
		}
		dest := m.prefix + ".inbox"
		raw, err := readMail(dir, dest)
		if err == nil && len(raw)+len(line)+1 > inboxLimit {
			err = errors.New("수신함 크기 한도 초과 · 256KiB")
		}
		if err == nil {
			err = publish(dir, dest, append(raw, line+"\n"...))
		}
		dir.Close()
		if err != nil {
			return err
		}
		m.seen[receipt] = true
		m.pending[key] = true
	}
	delete(m.pending, key)
	m.seen[key] = true
	m.history = append(m.history, line)
	m.report("메시지 · " + line)
	return nil
}
