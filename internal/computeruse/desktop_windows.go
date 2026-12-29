package computeruse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user = windows.NewLazySystemDLL("user32.dll")
var (
	visible    = user.NewProc("IsWindowVisible")
	title      = user.NewProc("GetWindowTextW")
	client     = user.NewProc("GetClientRect")
	foreground = user.NewProc("GetForegroundWindow")
	keyState   = user.NewProc("GetAsyncKeyState")
	dpi        = user.NewProc("SetThreadDpiAwarenessContext")
)

type rect struct{ L, T, R, B int32 }
type window struct {
	Identity string `json:"identity"`
	Token    string `json:"window"`
	Title    string `json:"title"`
	Width    int32  `json:"width"`
	Height   int32  `json:"height"`
	handle   uintptr
}

func readWindow(h uintptr) window {
	var pid uint32
	var buf [512]uint16
	var rc rect
	ok, _, _ := visible.Call(h)
	if ok == 0 {
		return window{}
	}
	n, _, _ := title.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return window{}
	}
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(h), &pid); err != nil {
		return window{}
	}
	ok, _, _ = client.Call(h, uintptr(unsafe.Pointer(&rc)))
	if ok == 0 {
		return window{}
	}
	s := windows.UTF16ToString(buf[:n])
	return window{token("i", h, pid), token("w", h, pid, s, rc), s, rc.R, rc.B, h}
}

// WatchPlan also observes Esc between calls and during model inference.
func WatchPlan(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		ticker := time.NewTicker(4 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if e := check(ctx); e != nil {
					if errors.Is(e, errActive) {
						return
					}
					cancel()
					return
				}
			}
		}
	}()
	return ctx, cancel
}
func check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if bg := background(ctx); bg != nil {
		active, _, _ := foreground.Call()
		if err := bg.check(active); err != nil {
			return err
		}
	}
	state, _, _ := keyState.Call(27)
	if state&0x8000 != 0 {
		return errors.New("Esc · computeruse 중단")
	}
	return nil
}
func (w window) verify(ctx context.Context) error {
	if err := check(ctx); err != nil {
		return err
	}
	if readWindow(w.handle).Token != w.Token {
		return stale
	}
	return nil
}
func execute(ctx context.Context, r Request) (Result, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if dpi.Find() == nil {
		if old, _, _ := dpi.Call(^uintptr(3)); old != 0 {
			defer dpi.Call(old)
		}
	}
	if err := check(ctx); err != nil {
		return Result{}, err
	}
	var list []window
	var target window
	next := user.NewProc("GetWindow")
	h, _, _ := user.NewProc("GetTopWindow").Call(0)
	for i := 0; h != 0 && i < 2048; i++ {
		if err := check(ctx); err != nil {
			return Result{}, err
		}
		w := readWindow(h)
		if w.Token != "" {
			if w.Token == r.Window {
				target = w
				break
			}
			if len(list) < 100 {
				list = append(list, w)
			}
		}
		h, _, _ = next.Call(h, 2)
	}
	if r.Action == "windows" {
		if bg := background(ctx); bg != nil {
			handles := make(map[string]uintptr, len(list))
			for _, w := range list {
				handles[w.Token] = w.handle
			}
			bg.mu.Lock()
			bg.windows = handles
			bg.mu.Unlock()
		}
		b, _ := json.Marshal(list)
		return Result{Text: string(b)}, nil
	}
	if target.handle == 0 {
		return Result{}, stale
	}
	if err := target.verify(ctx); err != nil {
		return Result{}, err
	}
	switch r.Action {
	case "inspect", "set", "invoke":
		return target.access(ctx, r)
	case "screenshot":
		return target.capture(ctx)
	case "pointclick", "click", "drag", "scroll", "key":
		return target.input(ctx, r)
	}
	return Result{}, invalid
}

func (w window) input(ctx context.Context, r Request) (Result, error) {
	h := w.handle
	// Allow the user to release the approval shortcut before changing focus.
	for deadline := time.Now().Add(time.Second); ; {
		if err := w.verify(ctx); err != nil {
			return Result{}, err
		}
		held := false
		for _, k := range []uintptr{1, 2, 16, 17, 18, 91, 92, 'Y'} {
			state, _, _ := keyState.Call(k)
			held = held || state&0x8000 != 0
		}
		if !held {
			break
		}
		if time.Now().After(deadline) {
			return Result{}, errors.New("키 또는 마우스 버튼을 먼저 놓으세요")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Only explicit foreground requests reach here. Activation is asynchronous.
	// Ask once, then wait for stable focus without repeatedly stealing it.
	active, _, _ := foreground.Call()
	activation := uintptr(1)
	if active != h {
		// A minimized target cannot receive client clicks until restored.
		if minimized, _, _ := user.NewProc("IsIconic").Call(h); minimized != 0 {
			user.NewProc("ShowWindowAsync").Call(h, 9)
			for end := time.Now().Add(time.Second); ; {
				if err := check(ctx); err != nil {
					return Result{}, err
				}
				if m, _, _ := user.NewProc("IsIconic").Call(h); m == 0 {
					break
				}
				if time.Now().After(end) {
					return Result{}, stale
				}
				time.Sleep(25 * time.Millisecond)
			}
			if err := w.verify(ctx); err != nil {
				return Result{}, err
			}
		}
		activation, _, _ = user.NewProc("SetForegroundWindow").Call(h)
	}
	stable, changes, peak := 0, 0, 0
	last := active
	wait := 3 * time.Second
	if activation == 0 {
		wait = 8 * time.Second
	}
	for deadline := time.Now().Add(wait); stable < 3; {
		if err := w.verify(ctx); err != nil {
			return Result{}, err
		}
		active, _, _ = foreground.Call()
		if last != active {
			changes++
			last = active
		}
		if active == h {
			stable++
			peak = max(peak, stable)
		} else {
			stable = 0
		}
		if time.Now().After(deadline) {
			return Result{}, fmt.Errorf("전경 확인 시간 초과 · 활성화 허용=%t, 전환=%d, 연속 일치=%d/3 · 대상 창을 확인하세요", activation != 0, changes, peak)
		}
		time.Sleep(30 * time.Millisecond)
	}
	verify := func() error {
		if err := w.verify(ctx); err != nil {
			return err
		}
		active, _, _ := foreground.Call()
		if active != h {
			return errors.New("포커스 변경 · 입력 중단, 이미 보낸 입력은 다시 실행하지 마세요")
		}
		return nil
	}
	if err := verify(); err != nil {
		return Result{}, err
	}
	if r.Action == "pointclick" {
		return w.access(ctx, r)
	}
	return w.sendInput(ctx, r, verify, nil)
}
func (w window) pointerClick(ctx context.Context, r Request, x, y int, api *object) (Result, error) {
	r.X, r.Y = &x, &y
	verify := func() error {
		if err := w.verify(ctx); err != nil {
			return err
		}
		if active, _, _ := foreground.Call(); active != w.handle {
			return stale
		}
		return nil
	}
	return w.sendInput(ctx, r, verify, api)
}
func (w window) sendInput(ctx context.Context, r Request, verify func() error, api *object) (Result, error) {
	h := w.handle
	if r.Action == "key" {
		keys := chord(*r.Text)
		if len(keys) == 0 {
			return Result{}, invalid
		}
		for _, key := range keys {
			if err := verify(); err != nil {
				return Result{}, err
			}
			if err := send(1, key, 0, 0); err != nil {
				return Result{}, err
			}
			defer send(1, key, 2, 0)
		}
	} else {
		move := func(x, y int) error {
			if x < 0 || y < 0 || x >= int(w.Width) || y >= int(w.Height) {
				return invalid
			}
			if err := verify(); err != nil {
				return err
			}
			pt := [2]int32{int32(x), int32(y)}
			ok, _, _ := user.NewProc("ClientToScreen").Call(h, uintptr(unsafe.Pointer(&pt)))
			if ok == 0 {
				return stale
			}
			under, _, _ := user.NewProc("WindowFromPoint").Call(uintptr(uint32(pt[0])) | uintptr(uint32(pt[1]))<<32)
			root, _, _ := user.NewProc("GetAncestor").Call(under, 2)
			if root != h {
				return stale
			}
			ok, _, _ = user.NewProc("SetCursorPos").Call(uintptr(pt[0]), uintptr(pt[1]))
			if ok == 0 {
				return stale
			}
			if api != nil {
				hit := api.get(7, uintptr(uint32(pt[0]))|uintptr(uint32(pt[1]))<<32)
				if hit == nil {
					return stale
				}
				defer hit.release()
				// WPF may expose the caption at the center of a button.
				if hit.number(21) == 50020 {
					var walker *object
					if !api.call(14, uintptr(unsafe.Pointer(&walker))) || walker == nil {
						return stale
					}
					defer walker.release()
					hit = walker.get(3, uintptr(unsafe.Pointer(hit)))
					if hit == nil {
						return stale
					}
					defer hit.release()
				}
				if hit.number(21) != 50000 || hit.describe(w).Token != r.Control {
					return fmt.Errorf("버튼 중앙의 접근성 대상 불일치: %w", stale)
				}
				var current [2]int32
				if ok, _, _ := user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&current))); ok == 0 || current != pt {
					return stale
				}
			}
			return verify()
		}
		if r.Action == "drag" && (*r.ToX >= int(w.Width) || *r.ToY >= int(w.Height)) {
			return Result{}, invalid
		}
		if err := move(*r.X, *r.Y); err != nil {
			return Result{}, err
		}
		if r.Action == "scroll" {
			// Wait for hover routing, then recheck focus, cursor and occlusion before a single wheel event.
			time.Sleep(80 * time.Millisecond)
			if err := verify(); err != nil {
				return Result{}, err
			}
			var cursor [2]int32
			pt := [2]int32{int32(*r.X), int32(*r.Y)}
			if ok, _, _ := user.NewProc("ClientToScreen").Call(h, uintptr(unsafe.Pointer(&pt))); ok == 0 {
				return Result{}, stale
			}
			if ok, _, _ := user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&cursor))); ok == 0 || cursor != pt {
				return Result{}, stale
			}
			under, _, _ := user.NewProc("WindowFromPoint").Call(uintptr(uint32(pt[0])) | uintptr(uint32(pt[1]))<<32)
			if root, _, _ := user.NewProc("GetAncestor").Call(under, 2); root != h {
				return Result{}, stale
			}
			if err := send(0, 0, 0x800, int32(*r.Steps*120)); err != nil {
				return Result{}, err
			}
		} else {
			if err := send(0, 0, 2, 0); err != nil {
				return Result{}, err
			}
			defer send(0, 0, 4, 0)
			if r.Action == "drag" {
				for i := 1; i <= 24; i++ {
					time.Sleep(10 * time.Millisecond)
					if err := move(*r.X+(*r.ToX-*r.X)*i/24, *r.Y+(*r.ToY-*r.Y)*i/24); err != nil {
						return Result{}, err
					}
				}
			}
		}
	}
	return Result{Text: "Input sent. Inspect again to verify."}, nil
}

// INPUT layout for Windows amd64/arm64. The union starts at byte 8.
func send(kind, key, flags uintptr, data int32) error {
	var input [5]uint64
	input[0] = uint64(kind)
	if kind == 1 {
		input[1] = uint64(key) | uint64(flags)<<32
	} else {
		input[2] = uint64(uint32(data)) | uint64(flags)<<32
	}
	n, _, err := user.NewProc("SendInput").Call(1, uintptr(unsafe.Pointer(&input)), unsafe.Sizeof(input))
	if n != 1 {
		return fmt.Errorf("SendInput failed: %w", err)
	}
	return nil
}
