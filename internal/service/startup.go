package service

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
)

type loginEntry struct{ file, text string }

// The native executable needs no Node executable or JS script argument.
func (s Server) loginEntry(platform, exe, appdata string) (loginEntry, error) {
	root, err := jscompat.Realpath(s.Dir)
	if err != nil {
		return loginEntry{}, err
	}
	key, err := config.ProjectKey(root)
	if err != nil {
		return loginEntry{}, err
	}
	name := "ollacode-" + key[:16]
	args := []string{exe, "service-login", root, key}
	for _, arg := range args {
		if strings.ContainsAny(arg, "\r\n\x00") {
			return loginEntry{}, errors.New("시작 경로에 줄바꿈을 사용할 수 없습니다.")
		}
	}
	var entry loginEntry
	switch platform {
	case "windows":
		if !filepath.IsAbs(appdata) {
			return entry, errors.New("Windows 시작 경로 확인 필요")
		}
		for i, arg := range args {
			if strings.ContainsAny(arg, "\"%") {
				return entry, errors.New("Windows 시작 경로 확인 필요")
			}
			args[i] = "\"" + arg + "\""
		}
		entry.file = filepath.Join(appdata, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", name+".cmd")
		entry.text = "@echo off\r\nsetlocal DisableDelayedExpansion\r\nchcp 65001 >nul\r\n" + strings.Join(args, " ") + "\r\n"
	case "darwin":
		xml := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
		for i, arg := range args {
			args[i] = "<string>" + xml.Replace(arg) + "</string>"
		}
		entry.file = filepath.Join(string(s.Home), "Library", "LaunchAgents", "dev."+name+".plist")
		entry.text = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict><key>Label</key><string>dev.` + name + "</string><key>ProgramArguments</key><array>" + strings.Join(args, "") + "</array><key>RunAtLoad</key><true/></dict></plist>\n"
	case "linux":
		quote := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, `$`, `\\$`, "\x60", "\\\\\x60", "%", "%%")
		for i, arg := range args {
			args[i] = "\"" + quote.Replace(arg) + "\""
		}
		entry.file = filepath.Join(string(s.Home), ".config", "autostart", name+".desktop")
		entry.text = "[Desktop Entry]\nType=Application\nName=Ollacode " + name + "\nExec=" + strings.Join(args, " ") + "\nTerminal=false\n"
	default:
		return entry, errors.New("지원하지 않는 로그인 환경")
	}
	return entry, nil
}

func (e loginEntry) matches(info os.FileInfo) bool {
	if !info.Mode().IsRegular() || jscompat.IsLink(e.file, info) || info.Size() != int64(len(e.text)) {
		return false
	}
	f, err := os.Open(e.file)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return false
	}
	links, err := permission.FileLinks(f)
	if err != nil || links != 1 {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(e.text)+1)))
	return err == nil && string(data) == e.text
}

func (e loginEntry) apply(action string) (string, error) {
	info, err := os.Lstat(e.file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if info != nil && !e.matches(info) {
		return "", errors.New("등록 파일이 변경되어 덮어쓰지 않습니다. " + e.file)
	}
	enabled := info != nil
	switch action {
	case "status":
	case "on":
		if !enabled {
			if err := os.MkdirAll(filepath.Dir(e.file), 0700); err != nil {
				return "", err
			}
			f, err := os.OpenFile(e.file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return "", err
			}
			_, err = f.WriteString(e.text)
			if err = errors.Join(err, f.Close()); err != nil {
				return "", err
			}
			enabled = true
		}
	case "off":
		if enabled {
			if err := os.Remove(e.file); err != nil {
				return "", err
			}
			enabled = false
		}
	default:
		return "", errors.New("service autostart on|off|status")
	}
	status := "OFF"
	if enabled {
		status = "ON"
	}
	return "로그인 시 작업 서버 " + status + " · " + e.file, nil
}

func (s Server) autostart(args []string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	entry, err := s.loginEntry(runtime.GOOS, exe, os.Getenv("APPDATA"))
	if err != nil {
		return "", err
	}
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	return entry.apply(action)
}
