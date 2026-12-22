// Package provider talks to the Claude, Codex and Antigravity command line programs.
// It builds their arguments and reads their output; starting and stopping processes
// is left to the Start function of the Client.
package provider

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Names lists the providers in the order 2.0.22 shows them.
var Names = []string{"ollama", "codex", "claude", "antigravity"}

var (
	binaries = map[string]string{"codex": "codex", "claude": "claude", "antigravity": "agy"}
	packages = map[string]string{"codex": "@openai/codex/bin/codex.js", "claude": "@anthropic-ai/claude-code/cli.js"}
	required = map[string][]string{
		"codex":       {"--model", "--json", "--sandbox", "--ephemeral"},
		"claude":      {"--model", "--effort", "--input-format", "--output-format", "--tools"},
		"antigravity": {"--model", "--effort", "--input-format", "--output-format", "--sandbox"},
	}
	levels     = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	flag       = regexp.MustCompile(`--[a-z][a-z-]*`)
	serverName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

// Check rejects a name that is not a provider.
func Check(name string) error {
	if !slices.Contains(Names, name) {
		return errors.New("지원하는 provider: " + strings.Join(Names, ", "))
	}
	return nil
}

// Access says what a program may do by itself.
type Access string

const (
	Model Access = "model" // answers only; Ollacode runs the tools
	Read  Access = "read"  // reads the workspace
	Edit  Access = "edit"  // edits the workspace
)

func (a Access) valid() bool { return a == Model || a == Read || a == Edit }

func object(pairs ...any) *jscompat.Value {
	o := jscompat.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		_ = o.Set(pairs[i].(string), pairs[i+1])
	}
	return o
}

// Invocation returns the arguments for one request and the text for standard input.
func Invocation(provider string, access Access, model, effort, prompt string, timeout time.Duration) (args []string, input string, err error) {
	if !access.valid() { // 2.0.22 treats an unknown value as read access
		return nil, "", errors.New("잘못된 접근 권한 · " + string(access))
	}
	var choice []string
	if model != "" {
		choice = append(choice, "--model", model)
	}
	if effort != "" {
		if !slices.Contains(levels, effort) {
			return nil, "", errors.New("잘못된 추론 수준")
		}
		if provider == "codex" {
			choice = append(choice, "-c", `model_reasoning_effort="`+effort+`"`)
		} else {
			choice = append(choice, "--effort", effort)
		}
	}
	pick := func(edit, other string) string {
		if access == Edit {
			return edit
		}
		return other
	}
	switch provider {
	case "codex":
		args = []string{"exec", "--ephemeral", "--skip-git-repo-check", "--sandbox", pick("workspace-write", "read-only"), "--json"}
		if access == Model {
			args = append(args, "--ignore-user-config", "--disable", "shell_tool", "--disable", "unified_exec", "-c", `web_search="disabled"`)
		}
		return append(append(args, choice...), "-"), prompt, nil
	case "claude":
		args = []string{"-p", "--output-format", "json", "--strict-mcp-config", "--no-session-persistence", "--permission-mode", pick("acceptEdits", "dontAsk")}
		switch access {
		case Model:
			args = append(args, "--tools", "")
		case Read:
			args = append(args, "--tools", "Read,Grep,Glob")
		}
		return append(args, choice...), prompt, nil
	case "antigravity":
		seconds := (timeout + time.Second - 1) / time.Second
		args = append([]string{"--input-format", "stream-json", "--output-format", "stream-json", "--print-timeout", fmt.Sprintf("%ds", seconds),
			"--sandbox", "--disable-slash-commands", "--mode", pick("accept-edits", "plan")}, choice...)
		if access != Edit {
			deny := []string{"write_file(*)", "command(*)", "mcp(*)", "read_url(*)", "execute_url(*)"}
			if access == Model {
				deny = append(deny, "read_file(*)")
			}
			args = append(args, "--settings", string(object("permissions", object("deny", deny)).Bytes()))
		}
		return args, string(object("event", "user", "message", object("content", prompt)).Bytes()) + "\n", nil
	}
	return nil, "", errors.New("외부 CLI가 아닙니다: " + provider)
}

// readOnlyFlags turns off the MCP servers in the output of "codex mcp list --json".
// Codex's sandbox covers shell commands, but MCP servers run outside it.
func readOnlyFlags(list string) ([]string, error) {
	servers, err := jscompat.Parse([]byte(list))
	if err != nil || servers.Kind() != jscompat.Array {
		return nil, errors.New("invalid MCP server list")
	}
	flags := slices.Clone(noPlugins)
	for _, s := range servers.Items() {
		if on := s.Get("enabled"); on.Kind() == jscompat.Bool && !on.Truthy() {
			continue
		}
		name := s.Get("name")
		if name.Kind() != jscompat.String || !serverName.MatchString(name.Text()) {
			return nil, errors.New("invalid MCP server name")
		}
		flags = append(flags, "-c", "mcp_servers."+name.Text()+".enabled=false")
	}
	return flags, nil
}

var noPlugins = []string{"--disable", "apps", "--disable", "plugins"}

// MissingFlags lists the options Ollacode needs that a help text does not mention.
func MissingFlags(provider, help string) (missing []string) {
	known := flag.FindAllString(help, -1)
	for _, f := range required[provider] {
		if !slices.Contains(known, f) {
			missing = append(missing, f)
		}
	}
	return missing
}

func setting(name, fallback string, allowed ...string) (string, bool) {
	v, ok := os.LookupEnv(name)
	if !ok {
		v = fallback
	}
	return v, slices.Contains(allowed, v)
}

// Isolation is "native" or "docker".
func Isolation() (string, error) {
	mode, ok := setting("OLLACODE_CLI_ISOLATION", "native", "native", "docker")
	if !ok {
		return "", errors.New("OLLACODE_CLI_ISOLATION=native 또는 docker")
	}
	return mode, nil
}

// Container is the docker command that runs a provider without host credentials or tools.
func Container(provider string, access Access, cwd string) ([]string, error) {
	binary, ok := binaries[provider]
	if !ok || !access.valid() {
		return nil, errors.New("격리 대상 오류")
	}
	args := []string{"docker", "run", "--rm", "--init", "-i", "--pull=never", "--user=1000:1000", "--read-only",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=160", "--memory=2048m", "--cpus=2",
		"--tmpfs=/tmp:rw,nosuid,nodev,size=256m", "--env=HOME=/home/agent", "--env=OLLACODE_DUO_CHILD=1",
		"--mount", "type=volume,source=ollacode-" + provider + "-home,target=/home/agent", "--workdir=/work"}
	network, ok := setting("OLLACODE_DOCKER_NETWORK", "default", "none", "default")
	if !ok {
		return nil, errors.New("Docker 네트워크 설정 오류")
	}
	if network == "none" {
		args = append(args, "--network=none")
	}
	if access == Model {
		args = append(args, "--tmpfs=/work:rw,nosuid,nodev,size=64m,uid=1000,gid=1000")
	} else {
		if cwd == "" {
			return nil, errors.New("격리 작업 경로 누락")
		}
		root, err := jscompat.Realpath(cwd)
		if err != nil {
			return nil, err
		}
		if strings.ContainsAny(root, "\r\n,\"") || filepath.Dir(root) == root {
			return nil, errors.New("격리 작업 경로 오류")
		}
		mount := "type=bind,source=" + root + ",target=/work"
		if access == Read {
			mount += ",readonly"
		}
		args = append(args, "--mount", mount)
	}
	return append(args, "--entrypoint", binary, "ollacode-"+provider+":local"), nil
}

// Executable finds the program of a provider and the arguments that must come first.
// On Windows it never returns a .cmd file: cmd.exe would reinterpret prompts and names.
func Executable(provider string, access Access, cwd string) ([]string, error) {
	mode, err := Isolation()
	if err != nil {
		return nil, err
	}
	if mode == "docker" {
		return Container(provider, access, cwd)
	}
	name, ok := binaries[provider]
	if !ok {
		return nil, errors.New("외부 CLI가 아닙니다: " + provider)
	}
	if runtime.GOOS != "windows" {
		return []string{name}, nil
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		if exe := filepath.Join(dir, name+".exe"); exists(exe) {
			return []string{exe}, nil
		}
		script := filepath.Join(dir, "node_modules", filepath.FromSlash(packages[provider]))
		if packages[provider] == "" || !exists(script) {
			continue
		}
		for _, d := range dirs { // Ollacode itself no longer runs in Node
			if node := filepath.Join(d, "node.exe"); exists(node) {
				return []string{node, script}, nil
			}
		}
		return nil, errors.New(name + " CLI가 npm으로 설치되어 Node.js가 필요합니다. Node.js를 PATH에 추가하세요.")
	}
	return nil, errors.New(name + " CLI를 설치하고 PATH 및 로그인을 확인하세요.")
}
