package provider

import (
	"os"

	"github.com/qqqqdh/ollacode/internal/proc"
)

// Start runs the command as a real program. It is what Client.Start is set to outside tests.
func Start(c Command) (Process, error) {
	p, err := proc.Start(proc.StreamSpec{Name: c.Path, Args: c.Args, Dir: c.Dir, Env: append(os.Environ(), c.Env...), Stderr: c.Stderr})
	if err != nil {
		return nil, err // not a nil *Stream in a non-nil Process
	}
	return p, nil
}
