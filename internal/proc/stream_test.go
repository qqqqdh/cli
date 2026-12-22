package proc

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func stream(t *testing.T, role string) (*Stream, *bytes.Buffer, string) {
	t.Helper()
	s, mark := spec(t, role, 0)
	diagnostic := &bytes.Buffer{}
	p, err := Start(StreamSpec{Name: s.Name, Env: s.Env, Stderr: diagnostic})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Stop)
	return p, diagnostic, mark
}

func TestConversation(t *testing.T) {
	p, diagnostic, _ := stream(t, "echo")
	lines := bufio.NewScanner(p.Stdout())
	for _, word := range []string{"하나", "two", "셋"} { // each answer arrives before the next question
		if _, err := io.WriteString(p, word+"\n"); err != nil {
			t.Fatal(err)
		}
		if !lines.Scan() || lines.Text() != "> "+word {
			t.Fatalf("%q %v", lines.Text(), lines.Err())
		}
	}
	p.CloseInput()
	if lines.Scan() {
		t.Fatal(lines.Text())
	}
	code, err := p.Wait()
	if code != 5 || err != nil || diagnostic.String() != strings.Repeat("e", 200_000)+"bye" {
		t.Fatal(code, err, diagnostic.Len())
	}
	p.Stop() // harmless after the end
	p.Stop()
}

func TestStopEndsTheStreamAndItsTree(t *testing.T) {
	p, _, mark := stream(t, "tree")
	out := bufio.NewReader(p.Stdout())
	if s, err := out.ReadString('\n'); s != "started\n" {
		t.Fatal(s, err)
	}
	waitFor(t, mark)
	from := time.Now()
	go p.Stop()
	p.Stop()
	if _, err := io.ReadAll(out); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(from); took > time.Second {
		t.Fatal("늦은 종료", took)
	}
	if alive(mark) {
		t.Fatal("손자 프로세스가 남았습니다")
	}
}

func TestStopFreesABlockedWriteAndUnreadOutput(t *testing.T) {
	p, _, _ := stream(t, "deaf")
	wrote := make(chan error, 1)
	go func() { _, err := p.Write(make([]byte, 8<<20)); wrote <- err }()
	time.Sleep(300 * time.Millisecond)
	p.Stop()
	if _, err := p.Wait(); err != nil { // nobody read Stdout
		t.Fatal(err)
	}
	select {
	case err := <-wrote:
		if err == nil {
			t.Fatal("읽지 않는 프로그램에 모두 썼습니다")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("쓰기가 끝나지 않습니다")
	}
}

func TestStreamStartFailure(t *testing.T) {
	if _, err := Start(StreamSpec{Name: "no-such-program-qa"}); err == nil || errors.Is(err, os.ErrClosed) {
		t.Fatal(err)
	}
}
