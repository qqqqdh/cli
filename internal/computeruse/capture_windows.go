package computeruse

import (
	"bytes"
	"context"
	"fmt"
	"golang.org/x/sys/windows"
	"image"
	"image/png"
	"unsafe"
)

func (w window) capture(ctx context.Context) (Result, error) {
	width, height := int(w.Width), int(w.Height)
	if width <= 0 || height <= 0 || int64(width)*int64(height) > 12000000 {
		return Result{}, invalid
	}
	gdi := windows.NewLazySystemDLL("gdi32.dll")
	dc, _, _ := user.NewProc("GetDC").Call(w.handle)
	if dc == 0 {
		return Result{}, stale
	}
	defer user.NewProc("ReleaseDC").Call(w.handle, dc)
	mem, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		return Result{}, stale
	}
	defer gdi.NewProc("DeleteDC").Call(mem)
	// Top-down 32-bit BI_RGB DIB. Print only the requested client area.
	info := [11]int32{40, w.Width, -w.Height, 32<<16 | 1}
	var data *byte
	bmp, _, _ := gdi.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if bmp == 0 {
		return Result{}, stale
	}
	defer gdi.NewProc("DeleteObject").Call(bmp)
	selectObj := gdi.NewProc("SelectObject")
	old, _, _ := selectObj.Call(mem, bmp)
	if old == 0 {
		return Result{}, stale
	}
	defer selectObj.Call(mem, old)
	if err := w.verify(ctx); err != nil {
		return Result{}, err
	}
	ok, _, _ := user.NewProc("PrintWindow").Call(w.handle, mem, 3)
	if ok == 0 {
		return Result{}, stale
	}
	if err := w.verify(ctx); err != nil {
		return Result{}, err
	}
	pix := unsafe.Slice(data, width*height*4)
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+2], pix[i+3] = pix[i+2], pix[i], 255
	}
	var out bytes.Buffer
	err := png.Encode(&out, &image.RGBA{Pix: pix, Stride: width * 4, Rect: image.Rect(0, 0, width, height)})
	return Result{Text: fmt.Sprintf("Client pixels %dx%d (origin top left)", width, height), PNG: out.Bytes()}, err
}
