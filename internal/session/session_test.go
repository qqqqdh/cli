package session

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// TestMain doubles as the child process of the crash and key tests.
func TestMain(m *testing.M) {
	home := config.Home(os.Getenv("OLLACODE_TEST_HOME"))
	switch os.Getenv("OLLACODE_TEST_CHILD") {
	case "seal":
		s, err := NewVault(home).Seal("x", "scope")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Print(s)
		return
	case "save": // until killed
		st, s := NewStore(home, NewVault(home)), sample(string(home), "0")
		_ = s.Doc.Set("id", "aaaaaaaa")
		for i := 0; ; i++ {
			_ = s.Doc.Set("messages", sample("", strings.Repeat(fmt.Sprint(i%10), 200000)).Doc.Get("messages"))
			if err := st.Save(s); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			if i == 1 {
				fmt.Println("ready")
			}
		}
	}
	os.Exit(m.Run())
}

func child(home config.Home, mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "OLLACODE_TEST_CHILD="+mode, "OLLACODE_TEST_HOME="+string(home))
	return cmd
}

func sample(cwd, text string) Session {
	s := New(cwd, "m")
	msg := func(role, content string) *jscompat.Value {
		m := jscompat.NewObject()
		_ = m.Set("role", role)
		_ = m.Set("content", content)
		return m
	}
	_ = s.Doc.Set("messages", jscompat.NewArray(msg("system", "s"), msg("user", text)))
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func text(s Session) string { return s.Messages()[0].Get("content").Text() }

func aside(t *testing.T, pattern string) []string {
	t.Helper()
	found, err := filepath.Glob(pattern)
	must(t, err)
	return found
}

func TestDamagedSessionIsKept(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	st := NewStore(home, NewVault(home))
	s := sample("p", "하나")
	must(t, st.Save(s))
	_ = s.Doc.Set("messages", sample("p", "둘").Doc.Get("messages"))
	must(t, st.Save(s))
	file := filepath.Join(home.Sessions(), s.ID()+".json")
	good, err := os.ReadFile(file)
	must(t, err)
	flipped := []byte(string(good))
	flipped[len(flipped)/2] ^= 1
	for i, broken := range [][]byte{flipped, good[:40], []byte("{}"), []byte(`{"messages":`)} {
		must(t, os.WriteFile(file, broken, 0o600))
		if list := st.List("p", 30); len(list) != 1 || text(list[0]) != "하나" {
			t.Fatal("previous version not used", i, list)
		}
		must(t, st.Save(s))
		kept := aside(t, file+".corrupt-*")
		if len(kept) != i+1 {
			t.Fatal("damaged file lost", i, kept)
		}
		if list := st.List("p", 30); len(list) != 1 || text(list[0]) != "둘" {
			t.Fatal("new version not saved", i)
		}
	}
}

func TestLostKeyKeepsOldFiles(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	s := sample("p", "이전 키")
	must(t, NewStore(home, NewVault(home)).Save(s))
	h, err := OpenHistory(home, NewVault(home), string(home))
	must(t, err)
	must(t, h.Add("이전 기록"))
	must(t, os.RemoveAll(filepath.Join(home.Dir(), "vault", "v1")))
	st := NewStore(home, NewVault(home))
	if len(st.List("p", 30)) != 0 {
		t.Fatal("read without the key")
	}
	must(t, st.Save(s))
	h, err = OpenHistory(home, st.vault, string(home))
	if !errors.Is(err, ErrDamaged) {
		t.Fatal(err)
	}
	must(t, h.Add("새 기록"))
	if len(aside(t, filepath.Join(home.Sessions(), "*.corrupt-*"))) != 1 || len(aside(t, filepath.Join(home.Dir(), "input-history-v2", "*.corrupt-*"))) != 1 {
		t.Fatal("files sealed with the old key must stay on disk")
	}
	if h, err = OpenHistory(home, st.vault, string(home)); err != nil || len(h.Items) != 1 {
		t.Fatal(h.Items, err)
	}
}

func TestFailedReplaceKeepsLastTurn(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	st := NewStore(home, NewVault(home))
	s := sample("p", "완료된 턴")
	must(t, st.Save(s))
	file := filepath.Join(home.Sessions(), s.ID()+".json")
	must(t, os.MkdirAll(filepath.Join(file+".previous", "x"), 0o700)) // cannot be replaced
	_ = s.Doc.Set("messages", sample("p", "저장 중").Doc.Get("messages"))
	if st.Save(s) == nil {
		t.Fatal("the failure must be reported")
	}
	if list := st.List("p", 30); len(list) != 1 || text(list[0]) != "완료된 턴" {
		t.Fatal(list)
	}
	if left := aside(t, filepath.Join(home.Sessions(), "*.tmp")); len(left) != 0 {
		t.Fatal("staged files left", left)
	}
}

func TestConcurrentSavesNeverTear(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	vault := NewVault(home)
	base := sample("p", "0")
	must(t, NewStore(home, vault).Save(base))
	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for w := range 4 {
		wg.Go(func() {
			st := NewStore(home, vault)
			for i := range 15 {
				s := Session{base.Doc.Clone()}
				_ = s.Doc.Set("messages", sample("p", strings.Repeat(fmt.Sprint(w), 5000+i)).Doc.Get("messages"))
				errs <- st.Save(s)
				if list := st.List("p", 30); len(list) != 1 {
					errs <- fmt.Errorf("unreadable during a save: %d", len(list))
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if left := aside(t, filepath.Join(home.Sessions(), "*.corrupt-*")); len(left) != 0 {
		t.Error("a healthy file was treated as damaged", left)
	}
}

func TestProcessesShareOneKey(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	sealed := make([]string, 6)
	var wg sync.WaitGroup
	for i := range sealed {
		wg.Go(func() {
			out, err := child(home, "seal").Output()
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				t.Errorf("%v: %s", err, exit.Stderr)
			}
			sealed[i] = string(out)
		})
	}
	wg.Wait()
	v := NewVault(home)
	for i, s := range sealed {
		if got, err := v.Unseal(s, "scope"); err != nil || got != "x" {
			t.Error(i, got, err)
		}
	}
	if left := aside(t, filepath.Join(home.Dir(), "vault", "new-*")); len(left) != 0 {
		t.Error(left)
	}
}

func TestKillDuringSave(t *testing.T) {
	for i := range 4 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			home := config.Home(t.TempDir())
			for round := range 2 {
				cmd := child(home, "save")
				out, err := cmd.StdoutPipe()
				must(t, err)
				must(t, cmd.Start())
				_, err = out.Read(make([]byte, 5))
				time.Sleep(time.Duration((i*2+round)*7) * time.Millisecond)
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				must(t, err)
				st := NewStore(home, NewVault(home))
				if _, err := st.read(filepath.Join(home.Sessions(), "aaaaaaaa.json"), "aaaaaaaa"); err != nil {
					t.Fatal("round", round, err)
				}
			}
		})
	}
}

func TestBrokenRecoveryRecordDoesNotHideOthers(t *testing.T) {
	t.Parallel()
	home := config.Home(t.TempDir())
	v := NewVault(home)
	old, err := NewRecovery(home, v, string(home))
	must(t, err)
	must(t, old.Save("이전 요청", nil, "s", true))
	bad := filepath.Join(old.dir, "bad.pending")
	must(t, os.WriteFile(bad, []byte("olla1.AAAA"), 0o600))
	r, err := NewRecovery(home, v, string(home))
	must(t, err)
	list, err := r.List()
	if len(list) != 1 || list[0].Request != "이전 요청" || err == nil {
		t.Fatal(list, err)
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal("damaged record removed")
	}
	if r.Discard(Record{File: filepath.Join(string(home), "other")}) == nil {
		t.Fatal("deleted outside the recovery folder")
	}
}

func TestMarkdownAndTimeAgo(t *testing.T) {
	now := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	for iso, want := range map[string]string{"2026-01-02T23:59:30.000Z": "방금", "2026-01-02T23:01:00.000Z": "59분 전", "2026-01-02T01:00:00.000Z": "23시간 전", "2026-01-01T00:00:00.000Z": "2일 전"} {
		if got := TimeAgo(iso, now); got != want {
			t.Error(iso, got)
		}
	}
}
