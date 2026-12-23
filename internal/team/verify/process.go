package verify

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/proc"
)

var errOutput = errors.New("검증 출력 한도 초과")

type output struct {
	stdout, stderr string
	code           int
}

// execFile limits stdout and stderr separately. Stop the process tree as
// soon as either stream exceeds its limit, even if the other stays silent.
type capped struct {
	buf    bytes.Buffer
	limit  int
	cancel context.CancelCauseFunc
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.limit-c.buf.Len() {
		c.cancel(errOutput)
		return len(p), nil
	}
	return c.buf.Write(p)
}

func environment(keys ...string) []string {
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func run(ctx context.Context, spec proc.StreamSpec, timeout time.Duration, limit int) (output, error) {
	if err := ctx.Err(); err != nil {
		return output{}, err
	}
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	out, diag := capped{limit: limit, cancel: cancel}, capped{limit: limit, cancel: cancel}
	spec.Stderr = &diag
	p, err := proc.Start(spec)
	if err != nil {
		return output{}, err
	}
	defer context.AfterFunc(ctx, p.Stop)()
	_ = p.CloseInput()
	_, readErr := io.Copy(&out, p.Stdout())
	if readErr != nil {
		p.Stop()
	}
	code, err := p.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return output{}, cause
	}
	if err = errors.Join(readErr, err); err != nil {
		return output{}, err
	}
	return output{strings.ToValidUTF8(out.buf.String(), "�"), strings.ToValidUTF8(diag.buf.String(), "�"), code}, nil
}
