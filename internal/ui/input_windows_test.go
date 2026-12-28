package ui

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

// Simulate a console batch that is larger in UTF-8 than the VT reader's
// 4096-byte buffer. There is no second input event to wake the reader.
func TestConsoleDrainsBufferedPaste(t *testing.T) {
	paste := strings.Repeat("한글🙂\n", 1800) + "끝문장"
	c := &consoleInput{input: bufio.NewReaderSize(strings.NewReader(paste), 64<<10), fd: ^uintptr(0)}
	if _, err := c.input.Peek(1); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	buf := make([]byte, 4096)
	for got.Len() < len(paste) {
		n, err := c.Read(buf)
		if err != nil || n == 0 {
			t.Fatalf("stalled after %d bytes: %v", got.Len(), err)
		}
		got.Write(buf[:n])
	}
	if got.String() != paste {
		t.Fatal("paste changed")
	}
}
