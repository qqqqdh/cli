package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var (
	cmdMeta   = regexp.MustCompile("[()\\][%!^\"`<>&|;, *?]")
	quoted    = regexp.MustCompile(`(\\*)"`)
	npmShim   = regexp.MustCompile(`(?i)node_modules[\\/]\.bin[\\/][^\\/]+\.cmd$`)
	batchFile = regexp.MustCompile(`(?i)\.(cmd|bat)$`)
)

// batch runs a batch file through cmd.exe with every argument escaped, as cross-spawn
// does. Windows would otherwise let cmd.exe act on characters such as & in an argument.
func batch(cmd *exec.Cmd) {
	// Windows adds a missing extension only when it starts the file, which is too late.
	file := cmd.Path
	if cmd.Dir != "" && !filepath.IsAbs(file) && filepath.VolumeName(file) == "" {
		file = filepath.Join(cmd.Dir, file)
	}
	if found, err := exec.LookPath(file); err == nil {
		file = found
	}
	file = strings.TrimRight(file, ". ") // Windows ignores these
	if !batchFile.MatchString(file) {
		return
	}
	if full, err := filepath.Abs(file); err == nil {
		file = full
	}
	escape := func(s string) string { return cmdMeta.ReplaceAllString(s, "^$0") }
	line := escape(file)
	for _, arg := range cmd.Args[1:] {
		arg = quoted.ReplaceAllString(arg, `$1$1\"`)
		arg += arg[len(strings.TrimRight(arg, `\`)):]
		arg = escape(`"` + arg + `"`)
		if npmShim.MatchString(file) { // these files hand their arguments to cmd.exe again
			arg = escape(arg)
		}
		line += " " + arg
	}
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	cmd.Path, cmd.Args = shell, []string{shell}
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`}
}
