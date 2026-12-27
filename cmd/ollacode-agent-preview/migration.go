package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/service"
	"github.com/qqqqdh/ollacode/internal/session"
)

func inspectNPM(h config.Home, cwd, pkg string) (string, error) {
	if !filepath.IsAbs(pkg) {
		pkg = filepath.Join(cwd, pkg)
	}
	b, err := installRead(filepath.Join(pkg, "package.json"), 1<<20)
	if err != nil {
		return "", err
	}
	var meta struct{ Name, Version string }
	if json.Unmarshal(b, &meta) != nil || meta.Name != "ollama-agent-cli" || meta.Version != "2.0.22" {
		return "", errors.New("ollama-agent-cli 2.0.22 설치 폴더를 확인하세요.")
	}
	if _, err = installRead(filepath.Join(pkg, "bin", "ollacode.js"), 2<<20); err != nil {
		return "", err
	}
	cfg, err := h.Load(cwd, false)
	if err != nil {
		return "", err
	}
	if len(cfg.Warnings) > 0 {
		return "", errors.Join(cfg.Warnings...)
	}
	vault := session.NewVault(h)
	rec, err := session.NewRecovery(h, vault, cwd)
	if err != nil {
		return "", err
	}
	pending, err := rec.List()
	if err != nil {
		return "", err
	}
	sessions := session.NewStore(h, vault).List(cwd, 100000)
	return fmt.Sprintf("npm 2.0.22 · 현재 프로젝트 세션 %d · 복구 가능 예약 %d", len(sessions), len(pending)), nil
}

// Keep encrypted bytes and relative names. Never follow links into other data.
func backupUser(ctx context.Context, h config.Home) (string, error) {
	parent := filepath.Join(installDir(h), "backups")
	if err := session.PrivateDirectory(parent); err != nil {
		return "", err
	}
	dest := filepath.Join(parent, atomicfile.UUID())
	if err := os.Mkdir(dest, 0700); err != nil {
		return "", err
	}
	for _, name := range []string{"config.json", "sessions", "recovery", "queue", "service", "vault"} {
		root := filepath.Join(h.Dir(), name)
		if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if jscompat.IsLink(path, info) {
				return errors.New("백업 경로 링크 거부")
			}
			rel, err := filepath.Rel(h.Dir(), path)
			if err != nil {
				return err
			}
			target := filepath.Join(dest, rel)
			if d.IsDir() {
				return os.Mkdir(target, 0700)
			}
			if name == "service" && (d.Name() == "pid" || d.Name() == "stop") {
				return nil
			}
			data, err := installRead(path, binaryLimit)
			if err != nil {
				return err
			}
			return atomicfile.Write(target, data, 0600)
		})
		if err != nil {
			return "", err
		}
	}
	if err := atomicfile.Write(filepath.Join(dest, "complete"), []byte("ok"), 0600); err != nil {
		return "", err
	}
	return dest, nil
}

func startInstalled(ctx context.Context, h config.Home, exe, cwd string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// The service must outlive the short-lived CLI that starts it.
	cmd := exec.CommandContext(ctx, exe, "service", "start")
	cmd.Dir = cwd
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("서비스 재시작 실패: %w", err)
	}
	status, err := (service.Server{Home: h, Dir: cwd}).Command(ctx, "status")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(status, "실행 중 ") {
		return errors.New("서비스 재시작 확인 실패")
	}
	return os.Remove(filepath.Join(installDir(h), "restart-service"))
}

func pauseService(ctx context.Context, h config.Home, cwd string) (bool, error) {
	dir, err := h.Storage(cwd, "service")
	if err != nil {
		return false, err
	}
	// Never start a service in a directory supplied by a recovery file.
	marker := filepath.Join(installDir(h), "restart-service")
	key := filepath.Base(dir)
	saved, err := installRead(marker, 128)
	pending := err == nil
	if pending && string(saved) != key {
		return false, errors.New("서비스를 중지한 원래 프로젝트에서 전환을 재개하세요.")
	}
	if !pending && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	pid := filepath.Join(dir, "pid")
	if _, err = os.Lstat(pid); errors.Is(err, fs.ErrNotExist) {
		return pending, nil
	} else if err != nil {
		return false, err
	}
	s := service.Server{Home: h, Dir: cwd}
	status, err := s.Command(ctx, "status")
	if err != nil || !strings.HasPrefix(status, "실행 중 ") {
		return pending, err
	}
	if strings.Contains(status, " · 진행 · ") || strings.Contains(status, " · 대기 · ") {
		return false, errBusy
	}
	if err = atomicfile.Write(marker, []byte(key), 0600); err != nil {
		return false, err
	}
	if _, err = s.Command(ctx, "stop"); err != nil {
		if !pending {
			err = errors.Join(err, os.Remove(marker))
		}
		return false, err
	}
	for range 100 {
		if _, err = os.Lstat(pid); errors.Is(err, fs.ErrNotExist) {
			return true, nil
		} else if err != nil {
			return true, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true, errBusy
}

func transition(ctx context.Context, h config.Home, cwd string, s installation, change func() error) (string, error) {
	dir := installDir(h)
	live := filepath.Join(dir, binaryName())
	restart, err := pauseService(ctx, h, cwd)
	if err != nil {
		return "", err
	}
	var backup string
	apply := func() error {
		lock, e := installLock(dir, "run.lock", true)
		if restart && errors.Is(e, errBusy) {
			for range 20 {
				time.Sleep(100 * time.Millisecond)
				lock, e = installLock(dir, "run.lock", true)
				if !errors.Is(e, errBusy) {
					break
				}
			}
		}
		if e != nil {
			return e
		}
		defer lock.Close()
		backup, e = backupUser(ctx, h)
		if e != nil {
			return e
		}
		return change()
	}
	err = apply()
	if restart {
		cleanup := context.WithoutCancel(ctx)
		exe := live
		if err != nil {
			if s.Active == nil {
				self, e := os.Executable()
				if e != nil {
					return backup, errors.Join(err, e)
				}
				exe = self
			} else if b, e := installRead(live, binaryLimit); e != nil || digestBinary(b) != s.Active.Digest {
				return backup, errors.Join(err, e, errors.New("기존 설치본 확인 실패 · update recover 필요"))
			}
		}
		if e := startInstalled(cleanup, h, exe, cwd); e != nil {
			if err != nil {
				return backup, errors.Join(err, e)
			}
			if s.Active == nil {
				self, le := os.Executable()
				if le != nil {
					return backup, errors.Join(e, le)
				}
				return backup, errors.Join(e, startInstalled(cleanup, h, self, cwd))
			}
			lock, le := installLock(dir, "run.lock", true)
			if le != nil {
				return backup, errors.Join(e, le)
			}
			restoreErr := s.restore(cleanup, dir)
			lock.Close()
			if restoreErr != nil {
				return backup, errors.Join(e, restoreErr)
			}
			return backup, errors.Join(e, startInstalled(cleanup, h, live, cwd))
		}
	}
	return backup, err
}
