package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

const historyLimit = 500

// History is the encrypted input history of one project.
type History struct {
	Items   []string
	file    string
	vault   *Vault
	damaged bool
}

// OpenHistory always returns a usable History. err explains why old entries are missing;
// Add then keeps the unreadable file under another name.
func OpenHistory(home config.Home, vault *Vault, cwd string) (*History, error) {
	h := &History{vault: vault}
	base, err := home.Storage(cwd, "input-history-v2")
	if err != nil {
		return h, err
	}
	h.file = base + ".jsonl"
	from := h.file
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		if legacy, err := home.Storage(cwd, "history"); err == nil {
			if _, err := os.Stat(legacy + ".jsonl"); err == nil {
				from = legacy + ".jsonl"
			}
		}
	}
	h.Items, err = readHistory(vault, from)
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	}
	h.damaged = err != nil && from == h.file
	return h, err
}

func readHistory(vault *Vault, file string) ([]string, error) {
	data, err := atomicfile.Read(file)
	if err != nil {
		return nil, err
	}
	text, err := vault.Unseal(string(data), "history:"+file)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDamaged, err)
	}
	var items []string
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			continue
		}
		v, err := jscompat.Parse([]byte(line))
		if err != nil || v.Kind() != jscompat.String {
			return nil, fmt.Errorf("%w: 입력 기록 형식", ErrDamaged)
		}
		items = append(items, v.Text())
	}
	return items[max(0, len(items)-historyLimit):], nil
}

// Add moves text to the end and saves. Secrets are masked in the file only.
func (h *History) Add(text string) error {
	h.Items = append(slices.DeleteFunc(slices.Clone(h.Items), func(s string) bool { return s == text }), text)
	h.Items = h.Items[max(0, len(h.Items)-historyLimit):]
	if h.file == "" {
		return errors.New("입력 기록 경로를 확인하세요")
	}
	lines := make([]string, len(h.Items))
	for i, s := range h.Items {
		lines[i] = string(jscompat.NewString(Mask(s)).Bytes())
	}
	if err := os.MkdirAll(filepath.Dir(h.file), 0o700); err != nil {
		return err
	}
	sealed, err := h.vault.Seal(strings.Join(lines, "\n"), "history:"+h.file)
	if err != nil {
		return err
	}
	if h.damaged {
		if err := atomicfile.SetAside(h.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		h.damaged = false
	}
	return atomicfile.Write(h.file, []byte(sealed), 0o600)
}
