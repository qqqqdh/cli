// Package computeruse provides single, explicitly approved desktop actions.
package computeruse

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"strings"
	"time"
	"unicode/utf8"
)

var parameters = map[string]string{
	"windows": "", "inspect": "window", "screenshot": "window", "pointclick": "window control", "invoke": "window control", "set": "window control text",
	"click": "window x y", "drag": "window x y to_x to_y", "scroll": "window x y steps", "key": "window text",
}

type Request struct {
	// TargetLabel is supplied only by the local executor, never by JSON tools.
	TargetLabel string  `json:"-"`
	Tab         string  `json:"-"`
	Action      string  `json:"action"`
	Window      string  `json:"window,omitempty"`
	Control     string  `json:"control,omitempty"`
	Text        *string `json:"text,omitempty"`
	X           *int    `json:"x,omitempty"`
	Y           *int    `json:"y,omitempty"`
	ToX         *int    `json:"to_x,omitempty"`
	ToY         *int    `json:"to_y,omitempty"`
	Steps       *int    `json:"steps,omitempty"`
}

type Result struct {
	Tab  string
	Text string
	PNG  []byte
}

var invalid = errors.New("computeruse: invalid action arguments")
var stale = errors.New("대상 변경 또는 미지원 · 창과 컨트롤을 다시 확인하세요")

func token(prefix string, parts ...any) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%s%x", prefix, sum[:8])
}

func Parse(data []byte) (Request, error) {
	var r Request
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || json.Unmarshal(data, &r) != nil {
		return r, invalid
	}
	required, ok := parameters[r.Action]
	keys := strings.Fields(required)
	if !ok || len(fields) != len(keys)+1 || fields["action"] == nil {
		return r, invalid
	}
	for _, k := range keys {
		if fields[k] == nil || string(fields[k]) == "null" {
			return r, invalid
		}
	}
	if r.Action != "windows" && !validToken(r.Window, "w") || (r.Action == "pointclick" || r.Action == "invoke" || r.Action == "set") && !validToken(r.Control, "c") {
		return r, invalid
	}
	if r.Text != nil && (utf8.RuneCountInString(*r.Text) > 4096 || strings.ContainsRune(*r.Text, 0)) {
		return r, invalid
	}
	if r.Action == "key" && len(chord(*r.Text)) == 0 {
		return r, invalid
	}
	if r.Steps != nil && (*r.Steps == 0 || *r.Steps < -10 || *r.Steps > 10) {
		return r, invalid
	}
	for _, p := range []*int{r.X, r.Y, r.ToX, r.ToY} {
		if p != nil && (*p < 0 || *p > 32767) {
			return r, invalid
		}
	}
	return r, nil
}
func validToken(s, p string) bool {
	return len(s) == 17 && strings.HasPrefix(s, p) && strings.Trim(s[1:], "0123456789abcdef") == ""
}

func chord(s string) []uintptr {
	parts := strings.Split(strings.ToLower(s), "+")
	var out []uintptr
	for i, v := range parts {
		if i < len(parts)-1 {
			k := map[string]uintptr{"ctrl": 17, "shift": 16, "alt": 18}[v]
			if k == 0 || strings.Count(strings.ToLower(s), v) > 1 {
				return nil
			}
			out = append(out, k)
			continue
		}
		k := map[string]uintptr{"tab": 9, "enter": 13, "backspace": 8, "delete": 46, "space": 32, "home": 36, "end": 35, "left": 37, "up": 38, "right": 39, "down": 40, "escape": 27, "pageup": 33, "pagedown": 34}[v]
		if len(v) == 1 && strings.Contains("abcdefghijklmnopqrstuvwxyz0123456789", v) {
			k = uintptr(strings.ToUpper(v)[0])
		}
		if k == 0 {
			return nil
		}
		return append(out, k)
	}
	return nil
}

// Serialize access even if a UI Automation provider blocks after cancellation.
var runAction = execute
var busy = make(chan struct{}, 1)

func Run(ctx context.Context, r Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	select {
	case busy <- struct{}{}:
	default:
		return Result{}, errors.New("computeruse busy")
	}
	limit := 15 * time.Second
	if r.Action == "inspect" {
		limit = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	// Wait for the read-only worker to be reaped before returning the lock.
	if r.Action == "inspect" {
		defer func() { <-busy }()
		out, err := runAction(ctx, r)
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return out, err
	}
	type reply struct {
		res Result
		err error
	}
	done := make(chan reply, 1)
	go func() {
		res, err := runAction(ctx, r)
		<-busy
		done <- reply{res, err}
	}()
	select {
	case <-ctx.Done():
		return Result{}, ctx.Err()
	case v := <-done:
		return v.res, v.err
	}
}
