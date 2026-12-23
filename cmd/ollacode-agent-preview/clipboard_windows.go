package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

func clipboardPNG(ctx context.Context) ([]byte, error) {
	cmd, err := clipboardCommand(ctx)
	if err != nil {
		return nil, err
	}
	return clipOutput(ctx, cmd)
}

func clipboardCommand(ctx context.Context) (*exec.Cmd, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	const script = `$ErrorActionPreference='Stop'
Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$image=[System.Windows.Forms.Clipboard]::GetImage()
if (!$image -or ([long]$image.Width * $image.Height -gt 24000000)) { exit 1 }
$stream=New-Object System.IO.MemoryStream
try {
 $image.Save($stream,[System.Drawing.Imaging.ImageFormat]::Png)
 if ($stream.Length -gt 20000000) { exit 1 }
 $stream.WriteTo([Console]::OpenStandardOutput())
} finally { $stream.Dispose(); $image.Dispose() }`
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-STA", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}
