package computeruse

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Bind only to the Excel pane under the approved HWND. The global active
// workbook may belong to another user window.
func excelWindow(h uintptr) *object {
	find := user.NewProc("FindWindowExW")
	for _, class := range []string{"XLDESK", "EXCEL7"} {
		name, _ := windows.UTF16PtrFromString(class)
		h, _, _ = find.Call(h, 0, uintptr(unsafe.Pointer(name)), 0)
		if h == 0 {
			return nil
		}
	}
	iid, _ := windows.GUIDFromString("{00020400-0000-0000-C000-000000000046}")
	var dispatch *object
	hr, _, _ := windows.NewLazySystemDLL("oleacc.dll").NewProc("AccessibleObjectFromWindow").Call(h, 0xfffffff0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dispatch)))
	if int32(hr) < 0 {
		return nil
	}
	return dispatch
}

// Read numeric properties only. Never call a method or property setter.
func excelNumber(o *object, name string) int32 {
	var zero windows.GUID
	var id int32
	key, _ := windows.UTF16PtrFromString(name)
	if !o.call(5, uintptr(unsafe.Pointer(&zero)), uintptr(unsafe.Pointer(&key)), 1, 0x409, uintptr(unsafe.Pointer(&id))) {
		return 0
	}
	var params [3]uint64
	var result [3]uint64
	defer automation.NewProc("VariantClear").Call(uintptr(unsafe.Pointer(&result)))
	if !o.call(6, uintptr(id), uintptr(unsafe.Pointer(&zero)), 0x409, 2, uintptr(unsafe.Pointer(&params)), uintptr(unsafe.Pointer(&result)), 0, 0) {
		return 0
	}
	return excelInteger(uint16(result[0]), result[1])
}
func excelInteger(kind uint16, bits uint64) int32 {
	switch kind {
	case 2:
		return int32(int16(bits))
	case 3:
		return int32(bits)
	case 5: // VT_R8: Excel returns Zoom as a Double.
		n := math.Float64frombits(bits)
		if n >= 1 && n <= 400 && math.Trunc(n) == n {
			return int32(n)
		}
	}
	return 0
}

type excelState struct{ view, zoom int32 }

func readExcel(o *object) excelState {
	return excelState{excelNumber(o, "View"), excelNumber(o, "Zoom")}
}
func (s excelState) valid() bool { return s.view >= 1 && s.view <= 3 && s.zoom >= 10 && s.zoom <= 400 }
func (w window) excelChange(ctx context.Context, o *object, before excelState) (string, error) {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if err := w.verify(ctx); err != nil {
			return "", err
		}
		if ok, _, _ := user.NewProc("IsWindowEnabled").Call(w.handle); ok == 0 {
			break
		}
		after := readExcel(o)
		if after.valid() && after != before {
			return fmt.Sprintf("Excel view %d -> %d, zoom %d%% -> %d%%", before.view, after.view, before.zoom, after.zoom), nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return "", errors.New("Excel 보기 또는 배율 변경 미확인 · 요청을 반복하지 말고 대화상자와 상태를 확인하세요")
}
