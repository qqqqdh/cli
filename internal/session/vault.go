// Package session stores conversations, input history and recovery records in the
// encrypted format of Ollacode 2.0.22.
package session

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
)

const (
	sealedPrefix = "olla1."
	ivSize       = 12
	tagSize      = 16
)

// ErrIntegrity means the text was changed, or sealed with another key or scope.
var ErrIntegrity = errors.New("세션 무결성 검사 실패")

// Vault seals text with a key only the current user can read.
type Vault struct {
	home config.Home
	mu   sync.Mutex
	aead cipher.AEAD
}

func NewVault(home config.Home) *Vault { return &Vault{home: home} }

func (v *Vault) cipher(create bool) (cipher.AEAD, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.aead != nil {
		return v.aead, nil
	}
	key, err := loadKey(filepath.Join(v.home.Dir(), "vault"), create)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	v.aead, err = cipher.NewGCM(block)
	return v.aead, err
}

func loadKey(dir string, create bool) ([]byte, error) {
	if err := privateDirectory(dir); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "v1", "session.key")
	info, err := os.Lstat(file)
	if create && errors.Is(err, fs.ErrNotExist) {
		if err := createKey(dir, file); err != nil {
			return nil, err
		}
		info, err = os.Lstat(file)
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("세션 키 파일 오류")
	}
	data, err := atomicfile.Read(file)
	if err != nil {
		return nil, err
	}
	key, err := unprotect(data)
	if err != nil || len(key) != 32 {
		return nil, errors.Join(errors.New("세션 키 읽기 실패"), err)
	}
	return key, nil
}

// createKey renames a complete directory into place, so of several processes
// starting together exactly one key wins and the others use it.
func createKey(dir, file string) error {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	wrapped, err := protect(raw)
	if err != nil || len(wrapped) == 0 {
		return errors.Join(errors.New("세션 키 보호 실패"), err)
	}
	stage, err := os.MkdirTemp(dir, "new-")
	if err != nil {
		return err
	}
	// Gone already after a successful rename.
	defer func() { _ = atomicfile.Retry(func() error { return os.RemoveAll(stage) }) }()
	if err := atomicfile.Write(filepath.Join(stage, "session.key"), wrapped, 0o600); err != nil {
		return err
	}
	return atomicfile.Retry(func() error {
		err := os.Rename(stage, filepath.Dir(file))
		if err != nil {
			if _, e := os.Lstat(file); e == nil {
				return nil // another process was first
			}
		}
		return err
	})
}

// Seal encrypts text. scope is authenticated and has to be given again to Unseal.
func (v *Vault) Seal(text, scope string) (string, error) {
	aead, err := v.cipher(true)
	if err != nil {
		return "", err
	}
	iv := make([]byte, ivSize)
	_, _ = rand.Read(iv)
	sealed := aead.Seal(nil, iv, []byte(text), []byte(scope))
	body, tag := sealed[:len(sealed)-tagSize], sealed[len(sealed)-tagSize:]
	// The file order is iv, tag, body; Go appends the tag instead.
	out := append(append(iv, tag...), body...)
	return sealedPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Unseal returns text without the prefix unchanged: old versions stored plain JSON.
func (v *Vault) Unseal(text, scope string) (string, error) {
	encoded, ok := strings.CutPrefix(text, sealedPrefix)
	if !ok {
		return text, nil
	}
	aead, err := v.cipher(false)
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) < ivSize+tagSize {
		return "", ErrIntegrity
	}
	iv, tag, body := data[:ivSize], data[ivSize:ivSize+tagSize], data[ivSize+tagSize:]
	plain, err := aead.Open(nil, iv, append(append([]byte{}, body...), tag...), []byte(scope))
	if err != nil {
		return "", ErrIntegrity
	}
	return string(plain), nil
}
