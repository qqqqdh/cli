package proc

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// An argument must stay an argument however the batch file is named.
func TestBatchArgumentsAreNotCommands(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o700)
	for _, file := range []string{"srv.cmd", "old.BAT", `sub\srv.cmd`} {
		os.WriteFile(filepath.Join(dir, file), []byte("@echo ran\r\n"), 0o700)
	}
	for _, name := range []string{dir + `\srv.cmd`, dir + `\srv`, dir + `\srv.`, dir + `\srv.cmd.`, dir + `\srv.cmd `, dir + `\old`, `.\srv`, `sub\srv`, `sub\..\srv`} {
		mark := filepath.Join(t.TempDir(), "mark")
		p, err := Start(StreamSpec{Name: name, Args: []string{"x&cd>" + mark}, Dir: dir})
		if err != nil {
			t.Logf("%q %v", name, err) // not started is safe
			continue
		}
		out, _ := io.ReadAll(p.Stdout())
		p.Wait()
		if _, err := os.Stat(mark); err == nil {
			t.Errorf("%q: 인수가 명령으로 실행됨", name)
		}
		if string(out) != "ran\r\n" {
			t.Errorf("%q %q", name, out)
		}
	}
}
