package duo

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestSnapshotLockedFile checks that another program may hold an unchanged file.
func TestSnapshotLockedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	apply(t, dir, []change{{"a.txt", "1"}, {"b.txt", "1"}})
	time.Sleep(3200 * time.Millisecond)
	first, err := take(context.Background(), dir, nil)
	must(t, err)
	apply(t, dir, []change{{"b.txt", "2"}})
	lock := func(name string) windows.Handle {
		p, err := windows.UTF16PtrFromString(filepath.Join(dir, name))
		must(t, err)
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		must(t, err)
		return h
	}
	a := lock("a.txt")
	defer windows.CloseHandle(a)
	second, err := take(context.Background(), dir, first)
	must(t, err)
	same(t, "changed", changes(first, second), []string{"b.txt"})
	b := lock("b.txt")
	defer windows.CloseHandle(b)
	if _, err := take(context.Background(), dir, first); err == nil {
		t.Error("a changed file was not read, but no error was reported")
	}
}
