package computeruse

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Vtable slots from UIAutomationClient.h. All COM objects are used and
// released on the same locked MTA thread.
type object struct{ table *[84]uintptr }

var ole = windows.NewLazySystemDLL("ole32.dll")
var automation = windows.NewLazySystemDLL("oleaut32.dll")

//go:uintptrescapes
func (o *object) call(slot int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(o.table[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(hr) >= 0
}
func (o *object) release() {
	if o != nil {
		o.call(2)
	}
}
func (o *object) get(slot int, arg uintptr) *object {
	var v *object
	if !o.call(slot, arg, uintptr(unsafe.Pointer(&v))) {
		return nil
	}
	return v
}
func (o *object) number(slot int) int32 {
	var v int32
	if !o.call(slot, uintptr(unsafe.Pointer(&v))) {
		return -1
	}
	return v
}
func (o *object) label(slot int) string {
	var s *uint16
	if !o.call(slot, uintptr(unsafe.Pointer(&s))) || s == nil {
		return ""
	}
	defer automation.NewProc("SysFreeString").Call(uintptr(unsafe.Pointer(s)))
	return windows.UTF16PtrToString(s)
}
func (o *object) runtimeID() []int32 {
	var arr uintptr
	if !o.call(4, uintptr(unsafe.Pointer(&arr))) || arr == 0 {
		return nil
	}
	defer automation.NewProc("SafeArrayDestroy").Call(arr)
	var upper int32
	hr, _, _ := automation.NewProc("SafeArrayGetUBound").Call(arr, 1, uintptr(unsafe.Pointer(&upper)))
	if hr != 0 || upper < 0 || upper > 127 {
		return nil
	}
	ids := make([]int32, upper+1)
	for i := int32(0); i <= upper; i++ {
		hr, _, _ = automation.NewProc("SafeArrayGetElement").Call(arr, uintptr(unsafe.Pointer(&i)), uintptr(unsafe.Pointer(&ids[i])))
		if hr != 0 {
			return nil
		}
	}
	return ids
}

type control struct {
	Selected *bool    `json:"selected,omitempty"`
	Label    string   `json:"label"`
	Role     string   `json:"role"`
	Token    string   `json:"control,omitempty"`
	Actions  []string `json:"actions,omitempty"`
}

var roles = map[int32]string{50000: "button", 50002: "checkbox", 50003: "combo", 50004: "edit", 50005: "link", 50007: "list item", 50011: "menu item", 50013: "radio", 50019: "tab", 50020: "text", 50025: "custom", 50030: "document", 50033: "pane"}

func (w window) access(ctx context.Context, r Request) (Result, error) {
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 0)
	if int32(hr) < 0 {
		return Result{}, stale
	}
	defer ole.NewProc("CoUninitialize").Call()
	// CUIAutomation8 / IUIAutomation2. The legacy client implicitly focuses
	// controls before Invoke and SetValue even if no SendInput is requested.
	cls, _ := windows.GUIDFromString("{E22AD333-B25F-460C-83D0-0581107395C9}")
	iid, _ := windows.GUIDFromString("{34723AFF-0C9D-49D0-9896-7AB52DF8CD8A}")
	var api, walker *object
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&api)))
	if int32(hr) < 0 || api == nil {
		return Result{}, stale
	}
	defer api.release()
	// put_AutoSetFocus(FALSE), then verify get_AutoSetFocus. Never fall back
	// to a client that would activate the user's other window.
	if !api.call(59, 0) || api.number(58) != 0 {
		return Result{}, errors.New("Windows 자동 포커스 해제 실패 · 작업 중단")
	}
	root := api.get(6, w.handle)
	if root == nil {
		return Result{}, stale
	}
	defer root.release()
	if !api.call(14, uintptr(unsafe.Pointer(&walker))) || walker == nil {
		return Result{}, stale
	}
	defer walker.release()
	app := windowApp(w)
	trackTab := app == "notepad.exe"
	var selected *object
	defer func() { selected.release() }()
	var tab string
	var result []control
	var chosen *object
	defer func() { chosen.release() }()
	count := 0
	partial := false
	const limit = 1000
	region, label, scoped := strings.Cut(r.TargetLabel, " :: ")
	if !scoped {
		label = r.TargetLabel
	} else if strings.TrimSpace(region) == "" || strings.TrimSpace(label) == "" {
		return Result{}, invalid
	}
	scope := appScope(app)
	if scoped && scope != nil {
		return Result{}, invalid
	}
	// Fetch the properties used by the walker in one provider call per node.
	// Keep the traversal bounds and re-read live state before writing.
	var cache *object
	if !api.call(20, uintptr(unsafe.Pointer(&cache))) || cache == nil {
		return Result{}, stale
	}
	defer cache.release()
	for _, property := range []uintptr{30003, 30005, 30010, 30019, 30022} {
		if !cache.call(3, property) {
			return Result{}, stale
		}
	}
	walk := func(slot int, from *object) *object {
		var next *object
		if !walker.call(slot, uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(cache)), uintptr(unsafe.Pointer(&next))) {
			partial = true
			return nil
		}
		return next
	}
	var visit func(*object, int, bool) error
	visit = func(parent *object, depth int, inside bool) error {
		if depth > 48 || count >= limit {
			partial = true
			return nil
		}
		for node := walk(10, parent); node != nil; {
			count++
			if err := check(ctx); err != nil {
				node.release()
				return err
			}
			if node.number(67) == 0 {
				role := node.number(53)
				name := node.label(55)
				if trackTab && role == 50019 {
					// UIA SelectionItemPattern.CurrentIsSelected, independent of the title.
					item := node.get(16, 10010)
					if item == nil {
						node.release()
						return stale
					}
					state := item.number(6)
					if state == 1 && selected == nil {
						id := node.runtimeID()
						if len(id) == 0 {
							item.release()
							node.release()
							return stale
						}
						selected, tab = item, token("t", w.Identity, id)
					} else {
						item.release()
						if state != 0 {
							node.release()
							return stale
						}
					}
				}
				if inside && node.number(70) == 0 && (label == "" || strings.EqualFold(name, label)) {
					c := node.describeFields(w, role, name, node.number(60) == 1)
					if scoped {
						c.Label = region + " :: " + c.Label
					}
					if c.Label != "" || len(c.Actions) > 0 {
						result = append(result, c)
					}
					if c.Token != "" && c.Token == r.Control {
						if chosen != nil {
							node.release()
							return stale
						}
						node.call(1)
						chosen = node
					}
				}
				nextInside := inside || (scoped && strings.EqualFold(name, region))
				descend := true
				if scope != nil {
					nextInside, descend = scope(node, depth, inside)
				}
				if descend {
					if err := visit(node, depth+1, nextInside); err != nil {
						node.release()
						return err
					}
				}
			}
			if count >= limit {
				partial = true
				node.release()
				break
			}
			next := walk(12, node)
			node.release()
			node = next
		}
		return nil
	}
	if err := visit(root, 0, !scoped && scope == nil); err != nil {
		return Result{}, err
	}
	if err := w.verify(ctx); err != nil {
		return Result{}, err
	}
	if r.Action == "inspect" {
		b, _ := json.Marshal(map[string]any{"controls": result, "partial": partial})
		return Result{Text: string(b), Tab: tab}, nil
	}
	if partial || chosen == nil || chosen.number(35) != 0 || chosen.number(38) != 0 || chosen.describe(w).Token != r.Control {
		return Result{}, stale
	}
	if r.Action == "pointclick" {
		var box rect
		if chosen.number(21) != 50000 || !chosen.call(43, uintptr(unsafe.Pointer(&box))) || box.R <= box.L || box.B <= box.T {
			return Result{}, stale
		}
		pt := [2]int32{int32((int64(box.L) + int64(box.R)) / 2), int32((int64(box.T) + int64(box.B)) / 2)}
		if ok, _, _ := user.NewProc("ScreenToClient").Call(w.handle, uintptr(unsafe.Pointer(&pt))); ok == 0 {
			return Result{}, stale
		}
		x, y := int(pt[0]), int(pt[1])
		return w.pointerClick(ctx, r, x, y, api)
	}
	before, _, _ := foreground.Call()
	lost := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	if before != w.handle {
		go func() {
			ticker := time.NewTicker(10 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if f, _, _ := foreground.Call(); f == w.handle {
						close(lost)
						return
					}
				}
			}
		}()
	}
	var excelResult string
	var excelErr error
	verified := false
	if r.Action == "invoke" {
		p := chosen.buttonPattern()
		if p == nil {
			return Result{}, stale
		}
		defer p.release()
		var sheet *object
		var initial excelState
		if app == "excel.exe" {
			if ok, _, _ := user.NewProc("IsWindowEnabled").Call(w.handle); ok == 0 {
				return Result{}, stale
			}
			sheet = excelWindow(w.handle)
			if sheet == nil {
				return Result{}, errors.New("Excel 창 확인 실패")
			}
			defer sheet.release()
			initial = readExcel(sheet)
			if !initial.valid() || chosen.describe(w).Token != r.Control {
				return Result{}, stale
			}
		}
		if err := w.verify(ctx); err != nil {
			return Result{}, err
		}
		if !p.call(3) {
			return Result{}, stale
		}
		if sheet != nil {
			excelResult, excelErr = w.excelChange(ctx, sheet, initial)
		}
	} else {
		if !chosen.textTarget(w, chosen.number(21)) {
			return Result{}, stale
		}
		p := chosen.get(16, 10002)
		if p == nil {
			return Result{}, stale
		}
		defer p.release()
		if p.number(5) != 0 {
			return Result{}, stale
		}
		s, err := windows.UTF16PtrFromString(*r.Text)
		if err != nil {
			return Result{}, err
		}
		if err := w.verify(ctx); err != nil {
			return Result{}, err
		}
		if trackTab && (selected == nil || r.Tab != tab || selected.number(6) != 1) {
			return Result{}, errors.New("메모장 탭 변경 또는 확인 불가 · 입력 중단")
		}
		if !p.call(3, uintptr(unsafe.Pointer(s))) {
			return Result{}, stale
		}
		// Compare locally. Do not include a field's previous or current value in output.
		for i := 0; i < 40; i++ {
			if i != 0 {
				time.Sleep(50 * time.Millisecond)
			}
			if check(ctx) != nil || chosen.number(35) != 0 || (selected != nil && selected.number(6) != 1) {
				break
			}
			current := chosen.get(16, 10002)
			if current == nil {
				continue
			}
			verified = current.matchesValue(*r.Text)
			current.release()
			if verified {
				break
			}
		}
	}
	after, _, _ := foreground.Call()
	select {
	case <-lost:
		after = w.handle
	default:
	}
	if before != w.handle && after == w.handle {
		return Result{}, errors.New("앱이 포커스를 가져왔습니다. 요청은 이미 전달됐으므로 반복하지 말고 결과를 확인하세요")
	}
	if excelErr != nil || excelResult != "" {
		return Result{Text: excelResult}, excelErr
	}
	if r.Action == "set" {
		if !verified {
			return Result{}, errors.New("값 변경 요청 전송 후 확인 실패 · 재시도하지 말고 결과를 확인하세요")
		}
		return Result{Text: "Value verified."}, nil
	}
	return Result{Text: "Action requested. Inspect again to verify."}, nil
}

func (p *object) matchesValue(want string) bool {
	var value *uint16
	if !p.call(4, uintptr(unsafe.Pointer(&value))) {
		return false
	}
	if value == nil {
		return want == ""
	}
	defer automation.NewProc("SysFreeString").Call(uintptr(unsafe.Pointer(value)))
	return windows.UTF16PtrToString(value) == want
}

// Modern Notepad exposes its editor as Document. Do not offer whole-document
// replacement on browser pages or embedded documents from another process.
func (o *object) textTarget(w window, role int32) bool {
	if role != 50030 {
		return role == 50004
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(w.handle), &pid); err != nil || pid == 0 || int32(pid) != o.number(20) {
		return false
	}
	return windowApp(w) == "notepad.exe"
}

func windowApp(w window) string {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(w.handle), &pid); err != nil || pid == 0 {
		return ""
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(proc)
	var path [1024]uint16
	n := uint32(len(path))
	if windows.QueryFullProcessImageName(proc, 0, &path[0], &n) != nil {
		return ""
	}
	return strings.ToLower(filepath.Base(windows.UTF16ToString(path[:n])))
}

// Both Invoke and Toggle expose the action at slot 3. Ignore untyped
// wrapper nodes around real buttons, and never toggle checkboxes here.
func (o *object) buttonPattern() *object {
	role := o.number(21)
	if role != 50000 && role != 50011 && role != 50005 {
		return nil
	}
	if p := o.get(16, 10000); p != nil {
		return p
	}
	if role == 50000 {
		return o.get(16, 10015)
	}
	return nil
}
func actionRole(role int32) bool {
	switch role {
	case 50000, 50011, 50005, 50004, 50030:
		return true
	}
	return false
}
func (o *object) describe(w window) control {
	return o.describeFields(w, o.number(21), o.label(23), o.number(28) == 1)
}
func (o *object) describeFields(w window, role int32, name string, enabled bool) control {
	c := control{Role: roles[role], Label: name}
	if !enabled || !actionRole(role) {
		return c
	}
	if p := o.buttonPattern(); p != nil {
		c.Actions = append(c.Actions, "invoke")
		if role == 50000 {
			if toggle := o.get(16, 10015); toggle != nil {
				state := toggle.number(4)
				toggle.release()
				if state == 0 || state == 1 {
					on := state == 1
					c.Selected = &on
				}
			}
		}
		p.release()
	}
	if o.textTarget(w, role) {
		if p := o.get(16, 10002); p != nil {
			if p.number(5) == 0 {
				c.Actions = append(c.Actions, "set")
			}
			p.release()
		}
	}
	if len(c.Actions) > 0 {
		if id := o.runtimeID(); len(id) > 0 {
			c.Token = token("c", w.Token, id, role, o.label(29), c.Label, c.Actions)
		} else {
			c.Actions = nil
		}
	}
	return c
}
