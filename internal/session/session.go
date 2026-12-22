package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

const isoTime = "2006-01-02T15:04:05.000Z"

// Session is a conversation document. Fields this package does not know
// (provider, checkpoint, …) are kept as they are.
type Session struct{ Doc *jscompat.Value }

func New(cwd, model string) Session {
	doc, now := jscompat.NewObject(), time.Now().UTC().Format(isoTime)
	for _, f := range [][2]string{{"id", atomicfile.UUID()[:8]}, {"cwd", cwd}, {"model", model}, {"created", now}, {"updated", now}, {"title", ""}} {
		_ = doc.Set(f[0], f[1])
	}
	_ = doc.Set("messages", jscompat.NewArray())
	return Session{doc}
}

func (s Session) ID() string                  { return s.Doc.Get("id").Text() }
func (s Session) CWD() string                 { return s.Doc.Get("cwd").Text() }
func (s Session) Title() string               { return s.Doc.Get("title").Text() }
func (s Session) Updated() string             { return s.Doc.Get("updated").Text() }
func (s Session) Messages() []*jscompat.Value { return s.Doc.Get("messages").Items() }

// Store reads and writes the sessions of one user.
type Store struct {
	home  config.Home
	vault *Vault
}

func NewStore(home config.Home, vault *Vault) *Store { return &Store{home, vault} }

// ErrDamaged marks a file that exists but cannot be decrypted or parsed.
var ErrDamaged = errors.New("손상된 기록")

func (st *Store) read(file, id string) (Session, error) {
	data, err := atomicfile.Read(file)
	if err != nil {
		return Session{}, err
	}
	text, err := st.vault.Unseal(string(data), "session:"+id)
	if errors.Is(err, ErrIntegrity) || errors.Is(err, fs.ErrNotExist) { // the latter: no key
		return Session{}, fmt.Errorf("%w: %s", ErrDamaged, filepath.Base(file))
	}
	if err != nil {
		return Session{}, err
	}
	doc, err := jscompat.Parse([]byte(text))
	if err != nil || doc.Get("id").Text() != id || doc.Get("updated").Kind() != jscompat.String || doc.Get("messages").Kind() != jscompat.Array {
		return Session{}, fmt.Errorf("%w: %s", ErrDamaged, filepath.Base(file))
	}
	return Session{doc}, nil
}

func (st *Store) write(file string, s Session) error {
	sealed, err := st.vault.Seal(string(s.Doc.MapStrings(Mask).Bytes()), "session:"+s.ID())
	if err != nil {
		return err
	}
	return atomicfile.Write(file, []byte(sealed), 0o600)
}

var sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Save stores the session and keeps the version before it as .previous. The first
// message is the system prompt and is not stored. s gets a new time and a title.
// A damaged file is set aside instead of being overwritten.
func (st *Store) Save(s Session) error {
	msgs := s.Messages()
	first := slices.IndexFunc(msgs, func(m *jscompat.Value) bool { return m.Get("role").Text() == "user" })
	if first < 0 {
		return nil
	}
	if !sessionID.MatchString(s.ID()) {
		return errors.New("세션 ID 오류")
	}
	if err := s.Doc.Set("updated", time.Now().UTC().Format(isoTime)); err != nil {
		return err
	}
	if s.Title() == "" {
		_ = s.Doc.Set("title", jscompat.Cut(jscompat.Collapse(msgs[first].Get("content").Text()), 80))
	}
	dir := st.home.Sessions()
	if err := privateDirectory(dir); err != nil {
		return err
	}
	file := filepath.Join(dir, s.ID()+".json")
	previous, err := st.read(file, s.ID())
	switch {
	case err == nil:
		err = st.write(file+".previous", previous)
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case errors.Is(err, ErrDamaged):
		err = atomicfile.SetAside(file)
	}
	if err != nil {
		return err
	}
	stored := s.Doc.Clone()
	_ = stored.Set("messages", jscompat.NewArray(withoutImages(msgs[1:])...))
	_ = stored.Set("managed", 1)
	if err := st.write(file, Session{stored}); err != nil {
		return err
	}
	if previous.Doc != nil {
		return nil
	}
	return archiveOlder(dir, 29, func(name string) bool {
		id := strings.TrimSuffix(name, ".json")
		old, err := st.read(filepath.Join(dir, name), id)
		managed, _ := old.Doc.Get("managed").Num()
		return err == nil && managed == 1 && old.CWD() == s.CWD() && id != s.ID()
	})
}

// withoutImages keeps only a note: images are large and already on disk.
func withoutImages(msgs []*jscompat.Value) []*jscompat.Value {
	out := make([]*jscompat.Value, len(msgs))
	for i, m := range msgs {
		out[i] = m
		if images := m.Get("images"); images.Truthy() {
			c := m.Clone()
			c.Delete("images")
			_ = c.Set("content", fmt.Sprintf("%s\n[이미지 %d개]", m.Get("content").Text(), len(images.Items())))
			out[i] = c
		}
	}
	return out
}

var liveName = regexp.MustCompile(`^[a-f0-9]{8}\.json$`)

// archiveOlder moves eligible sessions beyond the newest limit into archive/.
func archiveOlder(dir string, limit int, eligible func(string) bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	type item struct {
		name string
		time time.Time
	}
	var files []item
	for _, e := range entries {
		if !liveName.MatchString(e.Name()) {
			continue
		}
		info, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, item{e.Name(), info.ModTime()})
	}
	if len(files) <= limit {
		return nil
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].time.After(files[j].time) })
	files = slices.DeleteFunc(files, func(f item) bool { return !eligible(f.name) })
	if len(files) <= limit {
		return nil
	}
	archive := filepath.Join(dir, "archive")
	if err := privateDirectory(archive); err != nil {
		return err
	}
	for _, f := range files[limit:] {
		// Same number Node prints for mtimeMs.
		prefix := strconv.FormatFloat(float64(f.time.UnixNano())/1e6, 'f', -1, 64) + "-"
		for _, name := range []string{f.name + ".previous", f.name} {
			from, to := filepath.Join(dir, name), filepath.Join(archive, prefix+name)
			info, err := os.Lstat(from)
			if err != nil || !info.Mode().IsRegular() || info.ModTime().After(f.time) {
				continue // missing, or saved again since the listing
			}
			if _, err := os.Lstat(to); err == nil {
				continue
			}
			if err := atomicfile.Rename(from, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// either prefers the current file and falls back to the version before it.
func (st *Store) either(file, id string) (Session, bool) {
	for _, f := range []string{file, file + ".previous"} {
		if s, err := st.read(f, id); err == nil {
			return s, true
		}
	}
	return Session{}, false
}

// List returns the sessions of cwd, newest first.
func (st *Store) List(cwd string, limit int) []Session {
	entries, _ := os.ReadDir(st.home.Sessions())
	seen := map[string]bool{}
	var out []Session
	for _, e := range entries {
		id, ok := strings.CutSuffix(strings.TrimSuffix(e.Name(), ".previous"), ".json")
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		if s, ok := st.either(filepath.Join(st.home.Sessions(), id+".json"), id); ok && s.CWD() == cwd {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Updated() > out[j].Updated() })
	return out[:min(limit, len(out))]
}

var archivedName = regexp.MustCompile(`^[\d.]+-([a-f0-9]{8})\.json$`)

// Archived returns the archived sessions of cwd, newest first.
func (st *Store) Archived(cwd string) []Session {
	dir := filepath.Join(st.home.Sessions(), "archive")
	entries, _ := os.ReadDir(dir)
	var out []Session
	for _, e := range slices.Backward(entries) {
		m := archivedName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		if s, ok := st.either(filepath.Join(dir, e.Name()), m[1]); ok && s.CWD() == cwd {
			out = append(out, s)
		}
	}
	return out
}

// Markdown renders messages for /export.
func Markdown(msgs []*jscompat.Value) string {
	var parts []string
	for _, m := range msgs {
		content := m.Get("content").Text()
		switch m.Get("role").Text() {
		case "user":
			parts = append(parts, "## 🧑 사용자\n\n"+content)
		case "assistant":
			if content != "" {
				parts = append(parts, "## 🤖 ollacode\n\n"+content)
			}
			for _, c := range m.Get("tool_calls").Items() {
				f := c.Get("function")
				parts = append(parts, fmt.Sprintf("> 🔧 `%s` %s", f.Get("name").Text(), f.Get("arguments").Bytes()))
			}
		case "tool":
			parts = append(parts, fmt.Sprintf("<details><summary>결과: %s</summary>\n\n```\n%s\n```\n</details>", m.Get("tool_name").Text(), jscompat.Cut(content, 4000)))
		}
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// TimeAgo renders how long ago an updated time was.
func TimeAgo(iso string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	switch d := now.Sub(t); {
	case d < time.Minute:
		return "방금"
	case d < time.Hour:
		return fmt.Sprintf("%d분 전", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d시간 전", int(d/time.Hour))
	default:
		return fmt.Sprintf("%d일 전", int(d/(24*time.Hour)))
	}
}
