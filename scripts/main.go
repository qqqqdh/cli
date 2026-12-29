// Command scripts builds and tests Ollacode from the repository root.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"
)

type metadata struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	License     string `json:"license"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func run(args []string) error {
	if len(args) > 0 && (args[0] == "verify-wheel" || args[0] == "verify-shell") {
		return terminalCheck(strings.TrimPrefix(args[0], "verify-"), args[1:])
	}
	if len(args) > 0 && args[0] == "chat-test" {
		return chatTest(args[1:])
	}
	var pkg metadata
	if err := readJSON("package.json", &pkg); err != nil {
		return err
	}
	if pkg.Name != "ollama-agent-cli" {
		return errors.New("unexpected package name")
	}
	if pkg.Version == "" || !filepath.IsLocal(pkg.Version) || strings.ContainsAny(pkg.Version, "/\\ \t\n") {
		return errors.New("invalid package version")
	}
	if len(args) == 3 && args[0] == "field" {
		return field(args[1], args[2])
	}
	if len(args) == 2 && args[0] == "check-field" {
		return checkField(args[1])
	}
	switch strings.Join(args, " ") {
	case "isolation-check":
		return isolationCheck()
	case "compare":
		return compareModels()
	case "claude-evaluation":
		return evaluateScreens()
	case "nav17":
		entry, err := filepath.Abs("node_modules/typescript-language-server/lib/cli.mjs")
		if err != nil {
			return err
		}
		c := exec.Command("go", "test", "-count=1", "-v", "./internal/codenav", "-run", "^TestNav17$")
		c.Env = append(os.Environ(), "OLLACODE_NAV17=1", "OLLACODE_JS_LSP="+entry)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	case "", "build":
		if err := build(pkg, host, "core", "ollacode-core", host.binary("core")); err != nil {
			return err
		}
		return build(pkg, host, "native", "ollacode-agent-preview", "bin/ollacode.exe")
	case "--ui":
		return build(pkg, host, "ui", "ollacode-ui-preview", "ui-check/preview"+host.ext())
	case "--all", "pack", "release":
		for _, p := range platforms {
			if err := build(pkg, p, "native", "ollacode-agent-preview", p.binary("native")); err != nil {
				return err
			}
			if args[0] != "--all" {
				if err := pack(pkg, p); err != nil {
					return err
				}
			}
		}
		if args[0] == "release" {
			return install(pkg)
		}
		return nil
	case "test":
		bin, err := filepath.Abs("bin/ollacode.exe")
		if err != nil {
			return err
		}
		if err = entry(bin); err != nil {
			return err
		}
		fallthrough
	case "test-go":
		// Avoid replaying thousands of Windows PATH lookups in Go's test result cache.
		testArgs := []string{"test", "-count=1"}
		if runtime.GOOS == "windows" {
			testArgs = append(testArgs, "-p=2", "-timeout=20m")
		}
		c := exec.Command("go", append(testArgs, "./...")...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		return c.Run()
	case "legacy":
		return tests()
	case "check":
		return check()
	default:
		return errors.New("go run ./scripts [build|--all|--ui|pack|release|test|test-go|legacy|check|field SOURCE ROOT|check-field ROOT|compare|claude-evaluation|nav17]")
	}
}

type platform struct{ os, arch string }

var host = platform{runtime.GOOS, runtime.GOARCH}
var platforms = []platform{{"windows", "amd64"}, {"windows", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}}

func (p platform) npmOS() string {
	if p.os == "windows" {
		return "win32"
	}
	return p.os
}

func (p platform) cpu() string {
	if p.arch == "amd64" {
		return "x64"
	}
	return p.arch
}

func (p platform) String() string { return p.npmOS() + "-" + p.cpu() }

func (p platform) ext() string {
	if p.os == "windows" {
		return ".exe"
	}
	return ""
}

func (p platform) binary(kind string) string {
	return "bin/ollacode-" + kind + "-" + p.String() + p.ext()
}

func build(pkg metadata, p platform, kind, command, out string) error {
	c := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -X main.version="+pkg.Version, "-o", out, "./cmd/"+command)
	c.Env = append(os.Environ(), "GOOS="+p.os, "GOARCH="+p.arch, "CGO_ENABLED=0")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", kind, p, err)
	}
	fmt.Println(out, pkg.Version)
	return nil
}

func node(timeout time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, "node", args...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("%v: %w", args, err)
	}
	return nil
}

func tests() error {
	files, err := filepath.Glob("test/*.test.js")
	if err != nil || len(files) == 0 {
		return errors.New("missing JS regression tests")
	}
	var result error
	for _, file := range files {
		fmt.Println("Testing", file)
		if err := node(4*time.Minute, file); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func check() error {
	var pkg map[string]any
	var lock struct {
		Version  string
		Packages map[string]map[string]any
	}
	if err := readJSON("package.json", &pkg); err != nil {
		return err
	}
	if err := readJSON("package-lock.json", &lock); err != nil {
		return err
	}
	if pkg["version"] != lock.Version {
		return errors.New("lock version mismatch")
	}
	for _, key := range []string{"version", "dependencies", "optionalDependencies", "bin"} {
		if !reflect.DeepEqual(pkg[key], lock.Packages[""][key]) {
			return fmt.Errorf("lock mismatch: %s", key)
		}
	}
	count := 0
	for _, dir := range []string{"bin", "src", "scripts", "test", "qa-repro"} {
		err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !slices.Contains([]string{".go", ".js", ".mjs", ".cjs"}, filepath.Ext(file)) {
				return nil
			}
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			for line := range bytes.Lines(b) {
				if bytes.HasPrefix(line, []byte("<<<<<<< ")) || bytes.HasPrefix(line, []byte(">>>>>>> ")) {
					return fmt.Errorf("merge marker in %s", file)
				}
			}
			count++
			if filepath.Ext(file) == ".go" {
				return nil
			}
			return node(time.Minute, "--check", file)
		})
		if err != nil {
			return err
		}
	}
	fmt.Println("PASS syntax, merge markers and package metadata", count)
	return nil
}
