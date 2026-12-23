//go:build !windows

package main

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
)

func clipboardPNG(ctx context.Context) ([]byte, error) {
	switch runtime.GOOS {
	case "darwin":
		const script = `ObjC.import("AppKit");
const image = $.NSImage.alloc.initWithPasteboard($.NSPasteboard.generalPasteboard);
const bitmap = $.NSBitmapImageRep.imageRepWithData(image.TIFFRepresentation);
const png = bitmap.representationUsingTypeProperties($.NSBitmapImageFileTypePNG, $({}));
$.NSFileHandle.fileHandleWithStandardOutput.writeData(png);`
		return clipOutput(ctx, exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script))
	case "linux":
		b, err := clipOutput(ctx, exec.CommandContext(ctx, "/usr/bin/wl-paste", "--no-newline", "--type", "image/png"))
		if err == nil || ctx.Err() != nil {
			return b, err
		}
		return clipOutput(ctx, exec.CommandContext(ctx, "/usr/bin/xclip", "-selection", "clipboard", "-t", "image/png", "-o"))
	}
	return nil, errors.New("지원하지 않는 클립보드 환경입니다.")
}
