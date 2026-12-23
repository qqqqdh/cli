package verify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/session"
)

const (
	image         = "node:24-bookworm-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202"
	snapshotLimit = 256 << 20
)

var (
	excluded = regexp.MustCompile(`^(node_modules|credentials|secrets?|id_rsa|id_ed25519)(\.|$)|\.(pem|key|pfx|p12|kdbx)$`)
	errSize  = errors.New("격리 스냅샷이 256 MiB를 초과합니다.")
)

func dockerArgs(dir, relative, name string) ([]string, error) {
	if strings.Contains(dir, ",") {
		return nil, errors.New("임시 경로에 쉼표를 사용할 수 없습니다.")
	}
	return []string{"run", "--rm", "--name", name, "--pull=never", "--network=none", "--read-only", "--user=65534:65534",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=64", "--cpus=1", "--memory=384m",
		"--mount", "type=bind,src=" + dir + ",dst=/project,readonly", "--workdir=/project", "--tmpfs=/tmp:rw,noexec,nosuid,size=32m",
		image, "node", "--", "/project/" + filepath.ToSlash(relative)}, nil
}

func skip(file string) bool {
	for part := range strings.SplitSeq(file, "/") {
		if part == "" || strings.HasPrefix(part, ".") || excluded.MatchString(jscompat.LowerASCII(part)) {
			return true
		}
	}
	return false
}

// Copy through an opened project root. Check the opened file again so a
// replacement between path validation and opening cannot silently change it.
func copyTracked(ctx context.Context, root *os.Root, dest, rel string, left int64) (int64, error) {
	if err := permission.RestrictedPath(root.Name(), rel); err != nil {
		return 0, err
	}
	before, err := root.Lstat(rel)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !before.Mode().IsRegular() {
		return 0, nil
	}
	src, err := root.Open(rel)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return 0, err
	}
	links, err := permission.FileLinks(src)
	if err != nil {
		return 0, err
	}
	if !os.SameFile(before, info) || links != 1 {
		return 0, errors.New("제한 파일")
	}
	if info.Size() > left {
		return 0, errSize
	}
	target := filepath.Join(dest, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(contextReader{ctx, src}, left+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return 0, err
	}
	if n > left {
		return 0, errSize
	}
	return n, os.Chmod(target, 0444)
}

func snapshot(ctx context.Context, base, dir, rel string) error {
	spec := proc.StreamSpec{Name: "git", Args: []string{"-c", "core.fsmonitor=false", "ls-files", "--cached", "-z"}, Dir: base,
		Env: environment("PATH", "SystemRoot", "HOME", "USERPROFILE")}
	out, err := run(ctx, spec, 30*time.Second, 8<<20)
	if err != nil {
		return err
	}
	if out.code != 0 {
		return fmt.Errorf("git ls-files: %s", session.Mask(jscompat.StripVT(out.stderr)))
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	left := int64(snapshotLimit)
	for file := range strings.SplitSeq(out.stdout, "\x00") {
		if err := ctx.Err(); err != nil {
			return err
		}
		if skip(file) {
			continue
		}
		path, err := filepath.Localize(file)
		if err != nil {
			return err
		}
		n, err := copyTracked(ctx, root, dir, path, left)
		if err != nil {
			return err
		}
		left -= n
	}
	info, err := os.Stat(filepath.Join(dir, rel))
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("검증 파일을 먼저 Git에 추가하세요.")
	}
	// The non-root container user must be able to traverse nested directories,
	// even when the host has a restrictive umask.
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			return os.Chmod(path, 0755)
		}
		return nil
	})
}

type runner func(context.Context, proc.StreamSpec, time.Duration, int) (output, error)

// Isolated executes only in Docker, with no automatic image download.
func Isolated(ctx context.Context, dir, file string) (Result, error) {
	return isolated(ctx, dir, file, run)
}

func isolated(ctx context.Context, dir, file string, docker runner) (result Result, err error) {
	base, rel, err := target(dir, file)
	if err != nil {
		return Result{}, err
	}
	if !javascript(rel) {
		return Result{}, errors.New("isolate <추적 중인 JS 파일>")
	}
	tmp, err := os.MkdirTemp("", "ollacode-iso-")
	if err != nil {
		return Result{}, err
	}
	defer func() {
		if e := os.RemoveAll(tmp); e != nil {
			err = errors.Join(err, e)
		}
	}()
	// Keep the traversable snapshot inside a private temporary directory.
	project := filepath.Join(tmp, "project")
	if err := os.Mkdir(project, 0700); err != nil {
		return Result{}, err
	}
	if err := snapshot(ctx, base, project, rel); err != nil {
		return Result{}, err
	}
	name := "ollacode-" + atomicfile.UUID()
	args, err := dockerArgs(project, rel, name)
	if err != nil {
		return Result{}, err
	}
	spec := proc.StreamSpec{Name: "docker", Args: args, Dir: base, Env: environment("PATH", "SystemRoot", "HOME", "USERPROFILE", "APPDATA", "DOCKER_CONFIG", "DOCKER_CONTEXT", "DOCKER_HOST", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "XDG_RUNTIME_DIR")}
	out, err := docker(ctx, spec, time.Minute, 1<<20)
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, errOutput) {
		spec.Args = []string{"rm", "-f", name}
		_, _ = docker(context.WithoutCancel(ctx), spec, 5*time.Second, 1<<20)
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
	}
	if err != nil || out.code != 0 && out.code != 1 {
		return Result{}, errors.New("Docker 실행 불가 · 호스트에서 대신 실행하지 않습니다. docker pull " + image + " 및 Docker 상태를 확인하세요.")
	}
	log := out.stdout
	if out.code == 1 {
		log += "\n" + out.stderr
	}
	return Result{OK: out.code == 0, Log: tail(jscompat.StripVT(session.Mask(log)), 4000)}, nil
}
