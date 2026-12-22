package tools

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
)

const shellOutput = 262144

func runShell(cwd string, a args, _ bool) (*Prepared, error) {
	if a.Command == nil {
		return nil, &ArgError{"run_shell"}
	}
	ms := 120000.0
	if a.TimeoutMS != nil && *a.TimeoutMS != 0 {
		ms = *a.TimeoutMS
	}
	spec := proc.Spec{Name: "bash", Args: []string{"-lc", *a.Command}, Dir: cwd, Limit: shellOutput,
		Timeout: time.Duration(max(100, min(600000, ms)) * float64(time.Millisecond))}
	if runtime.GOOS == "windows" {
		spec.Name = "powershell.exe"
		spec.Args = []string{"-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding=[Text.Encoding]::UTF8; " + *a.Command}
	}
	return &Prepared{Run: func(ctx context.Context) (Output, error) {
		r, err := proc.Run(ctx, spec)
		if err != nil {
			return Output{}, err
		}
		text := orElse(jscompat.Trim(decode(r.Output)), "(no output)")
		if r.Truncated {
			text += "\n[output truncated 256 KiB]"
		}
		end := r.Reason
		if end == "" {
			end = fmt.Sprintf("exit code %d", r.Code)
			if r.Code < 0 {
				end = "exit code null"
			}
		}
		out := Output{Text: text + "\n[" + end + "]", Shell: true, Failed: r.Reason != "" || r.Code != 0}
		if r.Reason == "cancelled" {
			return out, context.Canceled
		}
		return out, nil
	}}, nil
}

// decode replaces broken UTF-8 the way Node's Buffer.toString does: one mark for the
// longest piece that could have started a character.
func decode(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			n = partial(b)
		}
		out.WriteRune(r)
		b = b[n:]
	}
	return out.String()
}

func partial(b []byte) int {
	lo, hi, size := byte(0x80), byte(0xbf), 1
	switch c := b[0]; {
	case c >= 0xc2 && c <= 0xdf:
		size = 2
	case c >= 0xe0 && c <= 0xef:
		size = 3
		if c == 0xe0 {
			lo = 0xa0
		} else if c == 0xed {
			hi = 0x9f
		}
	case c >= 0xf0 && c <= 0xf4:
		size = 4
		if c == 0xf0 {
			lo = 0x90
		} else if c == 0xf4 {
			hi = 0x8f
		}
	}
	n := 1
	for n < size && n < len(b) && b[n] >= lo && b[n] <= hi {
		lo, hi = 0x80, 0xbf
		n++
	}
	return n
}
