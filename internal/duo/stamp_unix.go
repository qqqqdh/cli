//go:build unix

package duo

import (
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// stamp identifies the state of a file without opening it. changed is the last time its
// content or its attributes changed; a program cannot set it back.
func stamp(path string) (id string, changed time.Time, err error) {
	var s unix.Stat_t
	if err := unix.Stat(path, &s); err != nil {
		return "", changed, err
	}
	return fmt.Sprint(s.Dev, ":", s.Ino, ":", s.Size, ":", s.Mtim, ":", s.Ctim, ":", s.Mode), time.Unix(s.Ctim.Unix()), nil
}
