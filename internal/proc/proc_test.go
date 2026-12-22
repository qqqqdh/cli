package proc

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary plays the child: PROC_ROLE says what it does.
func TestMain(m *testing.M) {
	mark := os.Getenv("PROC_MARK")
	child := func(role string, attach bool) {
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "PROC_ROLE="+role)
		if attach {
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
		}
		if err := c.Start(); err != nil {
			fmt.Println(err)
			os.Exit(9)
		}
	}
	switch role := os.Getenv("PROC_ROLE"); role {
	case "":
		os.Exit(m.Run())
	case "beat": // keeps proving that it is alive
		for i := 0; i < 400; i++ {
			if _, err := os.Stat(mark + ".stop"); err == nil {
				return
			}
			os.WriteFile(mark, []byte(fmt.Sprint(i)), 0o600)
			time.Sleep(50 * time.Millisecond)
		}
	case "tree":
		child("beat", true)
		fmt.Println("started")
		time.Sleep(20 * time.Second)
	case "leave":
		child("beat", false)
		fmt.Println("left")
	case "echo":
		io.WriteString(os.Stderr, strings.Repeat("e", 200_000)) // more than a pipe holds
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			fmt.Println("> " + in.Text())
		}
		io.WriteString(os.Stderr, "bye")
		os.Exit(5)
	case "deaf":
		io.WriteString(os.Stdout, strings.Repeat("o", 200_000))
		time.Sleep(20 * time.Second)
	case "flood":
		io.WriteString(os.Stdout, strings.Repeat("o", 700))
		io.WriteString(os.Stderr, strings.Repeat("e", 700))
		os.Exit(3)
	}
}

func spec(t *testing.T, role string, timeout time.Duration) (Spec, string) {
	mark := filepath.Join(t.TempDir(), "beat")
	return Spec{Name: os.Args[0], Env: append(os.Environ(), "PROC_ROLE="+role, "PROC_MARK="+mark), Timeout: timeout, Limit: 1000}, mark
}

func alive(mark string) bool {
	a, _ := os.ReadFile(mark)
	time.Sleep(400 * time.Millisecond)
	b, _ := os.ReadFile(mark)
	return string(a) != string(b)
}

func waitFor(t *testing.T, mark string) {
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(mark); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("자식이 시작되지 않았습니다")
}

func TestOutputLimitAndCode(t *testing.T) {
	s, _ := spec(t, "flood", 20*time.Second)
	r, err := Run(t.Context(), s)
	if err != nil || r.Code != 3 || r.Reason != "" || !r.Truncated || string(r.Output) != strings.Repeat("o", 700)+strings.Repeat("e", 300) {
		t.Fatalf("%+v %v", r, err)
	}
	s.Limit = 1400
	if r, _ := Run(t.Context(), s); r.Truncated || len(r.Output) != 1400 {
		t.Fatalf("%+v", r)
	}
	s.Limit = -1
	if r, err := Run(t.Context(), s); err != nil || r.Code != 3 || !r.Truncated || len(r.Output) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestStopEndsTheWholeTree(t *testing.T) {
	for _, reason := range []string{"timeout", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// The grandchild has to be up before the stop, however slowly programs start here.
			s, mark := spec(t, "tree", 6*time.Second)
			stop := time.Now().Add(s.Timeout)
			if reason == "cancelled" {
				s.Timeout = 60 * time.Second
				go func() {
					for ctx.Err() == nil {
						if _, err := os.Stat(mark); err == nil {
							stop = time.Now()
							cancel()
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
			}
			r, err := Run(ctx, s)
			late := time.Since(stop)
			if err != nil || r.Reason != reason || !strings.Contains(string(r.Output), "started") {
				t.Fatalf("%+v %v", r, err)
			}
			if late > time.Second { // the grandchild holds the pipe, so this also shows that it died
				t.Fatal("늦은 반환", late)
			}
			waitFor(t, mark)
			if alive(mark) {
				t.Fatal("손자 프로세스가 남았습니다")
			}
		})
	}
}

func TestBackgroundProgramOutlivesTheCommand(t *testing.T) {
	s, mark := spec(t, "leave", 20*time.Second)
	t.Cleanup(func() { os.WriteFile(mark+".stop", nil, 0o600); time.Sleep(300 * time.Millisecond) })
	r, err := Run(t.Context(), s)
	if err != nil || r.Code != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	waitFor(t, mark)
	if !alive(mark) {
		t.Fatal("정상 종료 뒤 배경 프로그램이 함께 끝났습니다")
	}
}

func TestStartFailure(t *testing.T) {
	if _, err := Run(t.Context(), Spec{Name: "no-such-program-qa", Timeout: time.Second}); err == nil {
		t.Fatal("오류가 필요합니다")
	}
}
