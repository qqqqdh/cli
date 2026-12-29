package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// A blocked COM read must not hold the desktop lock after its timeout.
// Only the read-only inspect operation crosses this process boundary.
func init() {
	const mode = "--ollacode-inspect-worker"
	if len(os.Args) == 2 && os.Args[1] == mode {
		var input struct{ Window, Label string }
		if json.NewDecoder(os.Stdin).Decode(&input) != nil || !validToken(input.Window, "w") {
			os.Exit(2)
		}
		out, err := execute(context.Background(), Request{Action: "inspect", Window: input.Window, TargetLabel: input.Label})
		if err != nil {
			json.NewEncoder(os.Stdout).Encode(err.Error())
		} else {
			json.NewEncoder(os.Stdout).Encode(out)
		}
		os.Exit(0)
	}
	runAction = func(ctx context.Context, r Request) (Result, error) {
		if r.Action != "inspect" {
			return execute(ctx, r)
		}
		exe, err := os.Executable()
		if err != nil {
			return Result{}, err
		}
		cmd := exec.CommandContext(ctx, exe, mode)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		raw, _ := json.Marshal(map[string]string{"Window": r.Window, "Label": r.TargetLabel})
		cmd.Stdin = bytes.NewReader(raw)
		b, err := cmd.Output()
		if err != nil {
			return Result{}, err
		}
		var msg string
		if json.Unmarshal(b, &msg) == nil {
			return Result{}, errors.New(msg)
		}
		var out Result
		err = json.Unmarshal(b, &out)
		return out, err
	}
}
