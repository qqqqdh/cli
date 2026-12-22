//go:build !windows

package permission

import (
	"errors"
	"os"
	"syscall"
)

func isNotDir(err error) bool { return errors.Is(err, syscall.ENOTDIR) }

func count(info os.FileInfo) (uint32, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.New("링크 수를 확인할 수 없습니다")
	}
	return uint32(st.Nlink), nil
}

func linkCount(path string) (uint32, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	return count(info)
}

// FileLinks reports the number of names of an open file.
func FileLinks(f *os.File) (uint32, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return count(info)
}
