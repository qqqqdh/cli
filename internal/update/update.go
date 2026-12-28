// Package update checks the configured 2.0.22 channel without installing a
// package, changing slots or advancing the interactive update timer.
package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

const (
	maxJSON    = 2_000_000
	maxArchive = 32 << 20
)

var (
	versionRE   = regexp.MustCompile(`^[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,6}$`)
	slotRE      = regexp.MustCompile(`^[a-f0-9-]{36}$`)
	errVersion  = errors.New("버전 형식 오류")
	errDigest   = errors.New("SHA-256 불일치")
	errDisabled = errors.New("자동 업데이트 꺼짐")
)

func newer(version, current string) (bool, error) {
	if !versionRE.MatchString(version) || !versionRE.MatchString(current) {
		return false, errVersion
	}
	parts := strings.Split(current, ".")
	for i, s := range strings.Split(version, ".") {
		a, _ := strconv.Atoi(s)
		b, _ := strconv.Atoi(parts[i])
		if a != b {
			return a > b, nil
		}
	}
	return false, nil
}

// Node's Buffer.from(sig, "base64") also accepts URL-safe encoding,
// embedded ASCII whitespace and signatures without trailing padding.
var signatureText = strings.NewReplacer("-", "+", "_", "/", " ", "", "\t", "", "\r", "", "\n", "")

func publicKey(key string) (ed25519.PublicKey, error) {
	key = strings.TrimSpace(key)
	block, rest := pem.Decode([]byte(key))
	if !strings.HasPrefix(key, "-----BEGIN PUBLIC KEY-----") || block == nil || block.Type != "PUBLIC KEY" || len(rest) != 0 {
		return nil, errors.New("Ed25519 공개키 필요")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	pub, ok := parsed.(ed25519.PublicKey)
	if err != nil || !ok {
		return nil, errors.New("Ed25519 공개키 필요")
	}
	return pub, nil
}

func verifySignature(b []byte, key, sig string) error {
	if key == "" || sig == "" {
		return errors.New("배포 공개키와 서명이 필요합니다.")
	}
	pub, err := publicKey(key)
	if err != nil {
		return err
	}
	sig = signatureText.Replace(strings.TrimSpace(sig))
	encoding := base64.StdEncoding
	if !strings.HasSuffix(sig, "=") {
		encoding = base64.RawStdEncoding
	}
	signature, err := encoding.DecodeString(sig)
	if err != nil || !ed25519.Verify(pub, b, signature) {
		return errors.New("배포 서명 오류")
	}
	return nil
}

func matches(sum []byte, digest string) bool {
	expected, err := hex.DecodeString(digest)
	return err == nil && bytes.Equal(sum, expected)
}

func authenticate(b []byte, digest, key, sig string) error {
	sum := sha256.Sum256(b)
	if !matches(sum[:], digest) {
		return errDigest
	}
	return verifySignature(b, key, sig)
}

// VerifyNative checks a detached signature over the exact manifest bytes
// before reading the candidate binary. The caller supplies the trusted key.
// This separate format is for standalone migration tests only.
func VerifyNative(manifest []byte, signature, key, current string, binary io.Reader) (string, error) {
	if err := verifySignature(manifest, key, signature); err != nil {
		return "", err
	}
	m, err := jscompat.Parse(manifest)
	if err != nil {
		return "", err
	}
	if m.Get("os").Text() != runtime.GOOS || m.Get("arch").Text() != runtime.GOARCH {
		return "", errors.New("배포 대상 불일치")
	}
	version := m.Get("version").Text()
	ok, err := newer(version, current)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("상위 버전 필요")
	}
	h := sha256.New()
	n, err := io.Copy(h, binary)
	if err != nil {
		return "", err
	}
	if n == 0 || !matches(h.Sum(nil), m.Get("sha256").Text()) {
		return "", errDigest
	}
	return version, nil
}

func limited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("업데이트 크기 초과")
	}
	return b, err
}

func readFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("업데이트 파일 오류")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limited(f, limit)
}

func readJSON(path string) (*jscompat.Value, error) {
	b, err := readFile(path, maxJSON)
	if err != nil {
		return nil, err
	}
	return jscompat.Parse(b)
}

// Configure preserves npm slots for rollback without executing their JS.
func Configure(root, cwd string, args []string) (string, error) {
	channel := map[string]any{"file": "GitHub qqqqdh/cli", "github": true}
	resolve := func(name string) string {
		if filepath.IsAbs(name) {
			return name
		}
		return filepath.Join(cwd, name)
	}
	switch {
	case len(args) == 1 && args[0] == "off":
		channel = nil
	case len(args) == 2 && args[0] == "github":
	case len(args) == 3 && args[0] == "watch":
		channel = map[string]any{"file": resolve(args[1])}
	default:
		return "", errors.New("update github 공개키.pem | watch manifest.json 공개키.pem | off")
	}
	if channel != nil {
		key, err := readFile(resolve(args[len(args)-1]), 16<<10)
		if err != nil {
			return "", err
		}
		if _, err = publicKey(string(key)); err != nil {
			return "", err
		}
		channel["key"] = string(key)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	lock := filepath.Join(root, "update.lock")
	f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer os.Remove(lock)
	if err = f.Close(); err != nil {
		return "", err
	}
	file := filepath.Join(root, "state.json")
	state, err := readJSON(file)
	if errors.Is(err, os.ErrNotExist) {
		state = jscompat.NewObject()
	} else if err != nil {
		return "", err
	}
	if state.Kind() != jscompat.Object {
		return "", errors.New("업데이트 상태 오류")
	}
	message := "자동 업데이트 꺼짐"
	if channel == nil {
		state.Delete("channel")
	} else {
		if err = state.Set("channel", channel); err != nil {
			return "", err
		}
		if err = state.Set("checked", 0); err != nil {
			return "", err
		}
		message = "업데이트 채널 설정 완료 · update check로 확인하세요."
	}
	if err := atomicfile.Write(file, state.Bytes(), 0600); err != nil {
		return "", err
	}
	return message, nil
}

// Check returns the verified candidate version, or "" when already current.
// root is ~/.ollacode/updates. An active npm slot takes precedence over base.
func Check(ctx context.Context, root, base string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	state, err := readJSON(filepath.Join(root, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", errDisabled
	}
	if err != nil {
		return "", err
	}
	channel := state.Get("channel")
	if channel.Kind() != jscompat.Object {
		return "", errDisabled
	}
	current := base
	if active := state.Get("active"); active.Truthy() {
		slot := active.Text()
		if !slotRE.MatchString(slot) {
			return "", errors.New("업데이트 슬롯 오류")
		}
		pkg, err := readJSON(filepath.Join(root, slot, "node_modules", "ollama-agent-cli", "package.json"))
		if err != nil {
			return "", err
		}
		current = pkg.Get("version").Text()
	}
	if !versionRE.MatchString(current) {
		return "", errVersion
	}
	key := channel.Get("key").Text()
	if channel.Get("github").Truthy() {
		if key == "" {
			return "", errors.New("update github 공개키.pem 으로 재설정하세요.")
		}
		return github(ctx, nil, current, key)
	}
	path := channel.Get("file").Text()
	if !filepath.IsAbs(path) {
		return "", errors.New("업데이트 채널 경로 오류")
	}
	m, err := readJSON(path)
	if err != nil {
		return "", err
	}
	version := m.Get("version").Text()
	if ok, err := newer(version, current); !ok {
		return "", err
	}
	b, err := readFile(filepath.Join(filepath.Dir(path), archiveName(version)), maxArchive)
	if err != nil {
		return "", err
	}
	if err := authenticate(b, m.Get("sha256").Text(), key, m.Get("signature").Text()); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return version, nil
}

func archiveName(version string) string { return "ollama-agent-cli-" + version + ".tgz" }
