package main

import (
	"bytes"
	"context"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestWindowsImageTransport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd, err := clipboardCommand(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the system helper with a synthetic bitmap, never the user's clipboard.
	last := len(cmd.Args) - 1
	source := "[System.Windows.Forms.Clipboard]::GetImage()"
	if strings.Count(cmd.Args[last], source) != 1 || !cmd.SysProcAttr.HideWindow {
		t.Fatal("unexpected image helper")
	}
	cmd.Args[last] = strings.Replace(cmd.Args[last], source, "[System.Drawing.Bitmap]::new(5, 3)", 1)
	if strings.Contains(strings.ToLower(cmd.Args[last]), "clipboard") {
		t.Fatal("clipboard access still present")
	}
	b, err := clipOutput(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != 5 || img.Bounds().Dy() != 3 {
		t.Fatal("incorrect bitmap", err)
	}
}
