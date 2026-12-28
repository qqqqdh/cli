package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/update"
)

const binaryLimit = 128 << 20

var errBusy = errors.New("실행 중인 미리보기, 워커 또는 업데이트를 종료한 뒤 별도 실행 파일에서 다시 시도하세요.")

type release struct {
	Manifest                   []byte
	Signature, Version, Digest string
}
type installation struct {
	Key                       string
	Active, Previous, Pending *release
}

func installDir(h config.Home) string { return filepath.Join(h.Dir(), "native-preview") }
func binaryName() string {
	if runtime.GOOS == "windows" {
		return "ollacode.exe"
	}
	return "ollacode"
}

func installLock(dir, name string, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockInstall(f, exclusive); err != nil {
		f.Close()
		return nil, fmt.Errorf("%w (%v)", errBusy, err)
	}
	return f, nil
}

// Keep the shared lease until process exit, including detached workers.
var runningLease *os.File

func holdInstalled(h config.Home, args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := installDir(h)
	managed := filepath.Join(dir, binaryName())
	if filepath.Clean(exe) != managed {
		// macOS may resolve /var to /private/var when launching the binary.
		a, err := os.Stat(managed)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := os.Stat(exe)
		if err != nil {
			return err
		}
		if !os.SameFile(a, b) {
			return nil
		}
	}
	if len(args) == 1 && args[0] == "--version" {
		return nil
	}
	runningLease, err = installLock(dir, "run.lock", false)
	if err != nil {
		return err
	}
	state, err := loadInstall(dir)
	if err != nil {
		return err
	}
	if state.Pending != nil || state.Active == nil || state.Active.Version != version {
		return errors.New("독립판 상태 확인 필요 · 별도 미리보기에서 update recover 실행")
	}
	return nil
}

func installRead(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("업데이트 파일 종류 또는 크기 오류")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, errors.New("업데이트 파일 변경 감지")
	}
	return data, nil
}

func loadInstall(dir string) (installation, error) {
	var s installation
	data, err := installRead(filepath.Join(dir, "install.json"), 2<<20)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

func (s installation) save(dir string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, "install.json"), b, 0600)
}

func digestBinary(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (r *release) cached(dir, key string) ([]byte, error) {
	if r == nil || len(r.Digest) != 64 || strings.Trim(r.Digest, "0123456789abcdef") != "" {
		return nil, errors.New("저장된 배포본 정보 오류")
	}
	b, err := installRead(filepath.Join(dir, r.Digest+".bin"), binaryLimit)
	if err != nil {
		return nil, err
	}
	v, err := update.VerifyNative(r.Manifest, r.Signature, key, "0.0.0", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if r.Version != v || r.Digest != digestBinary(b) {
		return nil, errors.New("저장된 배포본 불일치")
	}
	return b, nil
}

func probeNative(ctx context.Context, exe, want string) error {
	r, err := proc.Run(ctx, proc.Spec{Name: exe, Args: []string{"--version"}, Dir: filepath.Dir(exe), Timeout: 15 * time.Second, Limit: 4096})
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.Code != 0 || r.Reason != "" || r.Truncated || strings.TrimSpace(string(r.Output)) != want {
		return errors.New("독립판 시작 또는 버전 확인 실패")
	}
	return nil
}

func (s installation) restore(ctx context.Context, dir string) error {
	target := s.Active
	if target == nil {
		target = s.Pending
	} // first install interrupted before commit
	data, err := target.cached(dir, s.Key)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, binaryName())
	if err = atomicfile.Write(path, data, 0700); err != nil {
		return err
	}
	if err = probeNative(ctx, path, target.Version); err != nil {
		return err
	}
	s.Active, s.Pending = target, nil
	return s.save(dir)
}

// Commit only after the live path starts.
func (s installation) switchTo(ctx context.Context, dir string, next *release, data []byte, self bool) error {
	stage := filepath.Join(dir, atomicfile.UUID()+"-"+binaryName())
	if err := atomicfile.Write(stage, data, 0700); err != nil {
		return err
	}
	defer os.Remove(stage)
	if err := probeNative(ctx, stage, next.Version); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.Pending = next
	if err := s.save(dir); err != nil {
		return err
	}
	live := filepath.Join(dir, binaryName())
	// Windows allows moving the running image but not replacing it in place.
	// Both the image and this cache entry were verified before the transition.
	moved := runtime.GOOS == "windows" && self
	if moved {
		if err := atomicfile.Rename(live, filepath.Join(dir, s.Active.Digest+".bin")); err != nil {
			s.Pending = nil
			return errors.Join(err, s.save(dir))
		}
	}
	if err := atomicfile.Rename(stage, live); err != nil {
		if moved {
			return errors.Join(err, s.restore(context.WithoutCancel(ctx), dir))
		}
		s.Pending = nil
		if s.Active == nil {
			s.Key = ""
		}
		return errors.Join(err, s.save(dir))
	}
	err := probeNative(ctx, live, next.Version)
	if err == nil {
		committed := s
		committed.Active, committed.Previous, committed.Pending = next, s.Active, nil
		err = committed.save(dir)
	}
	if err != nil && s.Active != nil {
		return errors.Join(err, s.restore(context.WithoutCancel(ctx), dir))
	}
	return err
}

func nativeUpdate(ctx context.Context, h config.Home, cwd string, args []string) (string, error) {
	action := args[0]
	remote := action == "upgrade" && len(args) >= 2 && args[1] == "--github"
	if (remote && len(args) != 3) || (!remote && len(args) != map[string]int{"install": 3, "migrate": 4, "upgrade": 2, "native-status": 1, "rollback": 1, "recover": 1}[action]) {
		return "", errors.New("update install 배포폴더 공개키.pem | migrate 배포폴더 공개키.pem npm폴더 | upgrade 배포폴더 | upgrade --github 버전 | rollback | recover | native-status")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	policy, err := h.Policy("ollama")
	if err != nil {
		return "", err
	}
	if policy.HasSandbox || policy.Denied("read") || (remote && policy.Denied("network")) || (action != "native-status" && (policy.Denied("write") || policy.Denied("shell") || policy.Denied("edit"))) {
		return "", errors.New("독립판 업데이트 권한이 없습니다.")
	}
	var summary string
	if action == "migrate" {
		summary, err = inspectNPM(h, cwd, args[3])
		if err != nil {
			return "", err
		}
		summary += " · "
		action = "install"
	}
	dir := installDir(h)
	if runningLease != nil && action != "native-status" && action != "upgrade" && action != "rollback" {
		return "", errBusy
	}
	if action == "install" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || jscompat.IsLink(dir, info) {
		return "", errors.New("독립판 설치 경로 오류")
	}
	lock, err := installLock(dir, "update.lock", action != "native-status")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	s, err := loadInstall(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, binaryName())
	if action == "recover" {
		if s.Pending == nil && s.Active == nil {
			return "", errors.New("복구할 설치본 없음")
		}
		backup, err := transition(ctx, h, cwd, s, func() error { return s.restore(ctx, dir) })
		if err != nil {
			return "", err
		}
		return "복구 완료 · " + path + " · 백업 " + backup, nil
	}
	if s.Pending != nil {
		return "", errors.New("전환 중단 감지 · update recover 필요")
	}
	current := "0.0.0"
	if action == "install" {
		if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) || s.Active != nil || s.Key != "" {
			return "", errors.New("기존 설치 경로 보존 · update upgrade 사용")
		}
	} else {
		if s.Active == nil {
			return "", errors.New("독립판 미설치")
		}
		current = s.Active.Version
		if _, err = s.Active.cached(dir, s.Key); err != nil {
			return "", err
		}
		live, err := installRead(path, binaryLimit)
		if err != nil {
			return "", err
		}
		if digestBinary(live) != s.Active.Digest {
			return "", errors.New("설치본 변경 감지 · update recover 필요")
		}
		if action == "native-status" {
			return current + " · " + path, nil
		}
	}
	var next *release
	var data []byte
	if action == "rollback" {
		next = s.Previous
		if next == nil {
			return "", errors.New("이전 설치본 없음")
		}
		data, err = next.cached(dir, s.Key)
		if err != nil {
			return "", err
		}
	} else {
		resolve := func(p string) string {
			if filepath.IsAbs(p) {
				return p
			}
			return filepath.Join(cwd, p)
		}
		if action == "install" {
			key, e := installRead(resolve(args[2]), 16<<10)
			if e != nil {
				return "", e
			}
			s.Key = string(key)
		}
		var manifest, sig []byte
		if remote {
			manifest, sig, data, err = update.DownloadNative(ctx, args[2], current, s.Key, binaryLimit)
		} else {
			bundle := resolve(args[1])
			manifest, err = installRead(filepath.Join(bundle, "manifest.json"), 64<<10)
			if err == nil {
				sig, err = installRead(filepath.Join(bundle, "manifest.sig"), 4096)
			}
			if err == nil {
				data, err = installRead(filepath.Join(bundle, binaryName()), binaryLimit)
			}
		}
		if err != nil {
			return "", err
		}
		v, e := update.VerifyNative(manifest, string(sig), s.Key, current, bytes.NewReader(data))
		if e != nil {
			return "", e
		}
		next = &release{manifest, string(sig), v, digestBinary(data)}
		if err = atomicfile.Write(filepath.Join(dir, next.Digest+".bin"), data, 0600); err != nil {
			return "", err
		}
	}
	// The update lock protects the handoff to transition's exclusive run lock.
	self := runningLease != nil
	if self {
		if err := runningLease.Close(); err != nil {
			return "", err
		}
		runningLease = nil
	}
	backup, err := transition(ctx, h, cwd, s, func() error { return s.switchTo(ctx, dir, next, data, self) })
	if err != nil {
		return "", err
	}
	return summary + action + " 완료 · " + next.Version + " · " + path + " · 백업 " + backup, nil
}
