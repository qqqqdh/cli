package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Record is an interrupted request with the requests queued behind it.
type Record struct {
	Request string   `json:"request"`
	Items   []string `json:"items"`
	Session string   `json:"session"`
	PID     *int     `json:"pid"` // null once the owner closed normally
	Time    int64    `json:"time"`
	File    string   `json:"-"`
}

// Recovery keeps one encrypted record per process. Records are only listed; the
// user decides whether to queue them again.
type Recovery struct {
	vault     *Vault
	dir, file string
}

func NewRecovery(home config.Home, vault *Vault, cwd string) (*Recovery, error) {
	dir, err := home.Storage(cwd, "recovery")
	return &Recovery{vault, dir, filepath.Join(dir, atomicfile.UUID()+".pending")}, err
}

// Save replaces this process's record, or removes it when nothing is pending.
func (r *Recovery) Save(request string, items []string, session string, closed bool) error {
	if request == "" && len(items) == 0 {
		return remove(r.file)
	}
	if err := privateDirectory(r.dir); err != nil {
		return err
	}
	rec := Record{Request: Mask(request), Items: make([]string, len(items)), Session: session, Time: time.Now().UnixMilli()}
	for i, s := range items {
		rec.Items[i] = Mask(s)
	}
	if pid := os.Getpid(); !closed {
		rec.PID = &pid
	}
	doc, err := jscompat.From(rec)
	if err != nil {
		return err
	}
	sealed, err := r.vault.Seal(string(doc.Bytes()), r.file)
	if err != nil {
		return err
	}
	return atomicfile.Write(r.file, []byte(sealed), 0o600)
}

// List returns the records whose owner is gone, newest first. Unreadable records
// stay on disk and are reported in err next to the readable ones.
func (r *Recovery) List() ([]Record, error) {
	entries, err := os.ReadDir(r.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Record
	var bad []error
	for _, e := range entries {
		file := filepath.Join(r.dir, e.Name())
		if !strings.HasSuffix(file, ".pending") || file == r.file {
			continue
		}
		data, err := atomicfile.Read(file)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !strings.HasPrefix(string(data), sealedPrefix) {
			continue
		}
		rec := Record{File: file}
		var text string
		if err == nil {
			text, err = r.vault.Unseal(string(data), file)
		}
		if err == nil {
			var doc *jscompat.Value
			if doc, err = jscompat.Parse([]byte(text)); err == nil {
				err = doc.Decode(&rec)
			}
		}
		if err != nil {
			bad = append(bad, fmt.Errorf("복구 기록 %s: %w", e.Name(), err))
			continue
		}
		if rec.PID != nil && *rec.PID != 0 && alive(*rec.PID) {
			continue
		}
		out = append(out, rec)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out, errors.Join(bad...)
}

// Discard deletes a listed record after the user took it over or dismissed it.
func (r *Recovery) Discard(rec Record) error {
	if filepath.Dir(rec.File) != r.dir {
		return errors.New("복구 기록 경로 오류")
	}
	return remove(rec.File)
}

func remove(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
