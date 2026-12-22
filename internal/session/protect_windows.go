package session

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var (
	crypt32       = syscall.NewLazyDLL("crypt32.dll")
	protectData   = crypt32.NewProc("CryptProtectData")
	unprotectData = crypt32.NewProc("CryptUnprotectData")
)

type blob struct {
	size uint32
	data *byte
}

// protect and unprotect equal .NET ProtectedData with CurrentUser and no entropy.
func protect(b []byte) ([]byte, error)   { return dpapi(protectData, b) }
func unprotect(b []byte) ([]byte, error) { return dpapi(unprotectData, b) }

func dpapi(proc *syscall.LazyProc, b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("빈 키 파일")
	}
	const uiForbidden = 1
	in, out := blob{uint32(len(b)), &b[0]}, blob{}
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, uiForbidden, uintptr(unsafe.Pointer(&out)))
	if ok == 0 {
		return nil, fmt.Errorf("DPAPI: %w", err)
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(out.data)))
	return append([]byte{}, unsafe.Slice(out.data, out.size)...), nil
}

// restrict limits the directory to the current user and SYSTEM, with the same
// icacls call as 2.0.22.
func restrict(dir string) error {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"), dir,
		"/inheritance:r", "/grant:r", "*"+sid+":(OI)(CI)F", "*S-1-5-18:(OI)(CI)F")
	hideWindow(cmd)
	stop := time.AfterFunc(8*time.Second, func() { _ = cmd.Process.Kill() })
	defer stop.Stop()
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("폴더 권한 설정 실패: %w: %s", err, out)
	}
	return nil
}

func alive(pid int) bool {
	const queryLimited, stillActive, invalidParameter = 0x1000, 259, syscall.Errno(87)
	h, err := syscall.OpenProcess(queryLimited, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, invalidParameter) // unsure means alive
	}
	defer syscall.CloseHandle(h)
	var code uint32
	return syscall.GetExitCodeProcess(h, &code) != nil || code == stillActive
}

func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }
