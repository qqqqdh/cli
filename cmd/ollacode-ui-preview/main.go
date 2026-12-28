// Command ollacode-ui-preview is the stage 0.6 screen candidate. It is not part of
// the package: responses are simulated and only /read touches files, read-only.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/qqqqdh/ollacode/internal/coreclient"
	"github.com/qqqqdh/ollacode/internal/preview"
	"github.com/qqqqdh/ollacode/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ollacode-ui-preview:", err)
		os.Exit(1)
	}
}

func run() error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	var trace ui.Trace
	var onCore func(coreclient.Event)
	var onEmit func(preview.Event)
	if path := os.Getenv("OLLACODE_UI_TRACE"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		defer f.Close()
		w := bufio.NewWriter(f)
		defer w.Flush()
		var mu sync.Mutex
		enc := json.NewEncoder(w)
		write := func(kind, run, typ, state string, seq, step int, at time.Time) {
			mu.Lock()
			defer mu.Unlock()
			enc.Encode(map[string]any{"kind": kind, "runId": run, "seq": seq, "type": typ, "state": state, "step": step, "us": at.UnixMicro()})
		}
		trace = func(kind string, e preview.Event) {
			write(kind, e.RunID, e.Type, e.State, e.Seq, e.Step, time.Now())
		}
		onEmit = func(e preview.Event) { write("emit", e.RunID, e.Type, e.State, e.Seq, e.Step, e.At) }
		onCore = func(e coreclient.Event) { write("core", e.RunID, e.Type, e.State, e.Seq, 0, time.Now()) }
	}
	engine, err := preview.New(cwd, "preview", onCore, onEmit)
	if err != nil {
		return err
	}
	defer engine.Close()
	if ack := os.Getenv("OLLACODE_UI_ACK"); ack != "" && trace != nil {
		engine.WaitFrame = func(ctx context.Context, step int) {
			deadline := time.NewTimer(15 * time.Second)
			defer deadline.Stop()
			tick := time.NewTicker(5 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-deadline.C:
					return
				case <-tick.C:
					if data, err := os.ReadFile(ack); err == nil && string(data) == strconv.Itoa(step) {
						return
					}
				}
			}
		}
	}
	screen := ui.NewScreen(engine)
	program := ui.New(screen, trace)
	go engine.Forward(func(e preview.Event) { program.Send(e) })
	if err := ui.Run(program); err != nil {
		return err
	}
	if screen.Missing > 0 {
		return fmt.Errorf("이벤트 누락 %d건", screen.Missing)
	}
	return nil
}
