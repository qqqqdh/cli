// Package atomicfile replaces files without ever exposing a partial write.
package atomicfile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// Retry repeats f during the short sharing conflicts Windows reports while another
// process reads, replaces or changes the access of the same file or folder.
func Retry(f func() error) error {
	var err error
	for i := range 40 {
		if err = f(); err == nil || !busy(err) {
			return err
		}
		time.Sleep(time.Duration(min(i+1, 25)) * time.Millisecond)
	}
	return err
}

func Read(path string) (data []byte, err error) {
	err = Retry(func() error { data, err = os.ReadFile(path); return err })
	return data, err
}

func Rename(from, to string) error {
	return Retry(func() error { return os.Rename(from, to) })
}

// Write stores data next to path, flushes it and then replaces path. On any
// failure the previous content stays in place and the staged file is removed.
func Write(path string, data []byte, perm fs.FileMode) (err error) {
	staged := fmt.Sprintf("%s.%s.tmp", path, UUID())
	f, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(staged)
		}
	}()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return Rename(staged, path)
}

// SetAside keeps an unreadable file under a name no reader looks at.
func SetAside(path string) error {
	return Rename(path, fmt.Sprintf("%s.corrupt-%d-%s", path, time.Now().UnixMilli(), UUID()[:8]))
}

// UUID returns a random version 4 UUID.
func UUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
