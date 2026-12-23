package duo

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// TestRefusedReplaceKeepsOriginal checks files that can be read but not replaced: one that
// another program holds open and a read-only one.
func TestRefusedReplaceKeepsOriginal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	apply(t, dir, []change{{"held.txt", "이전"}, {"fixed.txt", "이전"}})
	must(t, os.Chmod(filepath.Join(dir, "fixed.txt"), 0o444))
	p, err := windows.UTF16PtrFromString(filepath.Join(dir, "held.txt"))
	must(t, err)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	must(t, err)
	defer windows.CloseHandle(h)
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	w := &workspace{dir, root, map[string]string{}, contextLimit}
	for _, name := range []string{"held.txt", "fixed.txt"} {
		_, err := w.inspect(jscompat.NewString(name))
		must(t, err)
		changed, err := w.write(context.Background(), jscompat.NewString(name), jscompat.NewString("새 내용"))
		if err == nil || changed || strings.Contains(err.Error(), "남아 있을 수") || strings.Contains(err.Error(), dir) {
			t.Error(name, changed, err)
		}
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, map[string]string{"held.txt": "이전", "fixed.txt": "이전"}) {
		t.Error(got)
	}
}
