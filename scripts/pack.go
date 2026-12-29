package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func archive(pkg metadata, p platform) string {
	dir := os.Getenv("OLLACODE_ARTIFACTS")
	if dir == "" {
		dir = "dist"
	}
	return filepath.Join(dir, p.String(), pkg.Name+"-"+pkg.Version+".tgz")
}

func pack(pkg metadata, p platform) error {
	file := archive(pkg, p)
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "pack-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(f, hash))
	tw := tar.NewWriter(gz)
	put := func(name string, mode int64, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: "package/" + filepath.ToSlash(name), Mode: mode, Size: int64(len(b))}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	bin := "bin/ollacode" + p.ext()
	manifest, err := json.Marshal(struct {
		metadata
		OS  []string          `json:"os"`
		CPU []string          `json:"cpu"`
		Bin map[string]string `json:"bin"`
	}{pkg, []string{p.npmOS()}, []string{p.cpu()}, map[string]string{"ollacode": bin}})
	if err != nil {
		return err
	}
	if err = put("package.json", 0644, manifest); err != nil {
		return err
	}
	b, err := os.ReadFile(p.binary("native"))
	if err != nil {
		return err
	}
	if !bytes.Contains(b, []byte(pkg.Version)) {
		return fmt.Errorf("%s version mismatch", p)
	}
	if err = put(bin, 0755, b); err != nil {
		return err
	}
	for _, name := range []string{"skills", "README.md", "CHANGELOG.md", "LICENSE"} {
		if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err = filepath.WalkDir(name, func(n string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("unexpected package path: %s", n)
			}
			data, e := os.ReadFile(n)
			if e != nil {
				return e
			}
			return put(n, 0644, data)
		})
		if err != nil {
			return err
		}
	}
	if err = errors.Join(tw.Close(), gz.Close(), f.Close()); err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), 0644); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), file); err != nil {
		return err
	}
	return os.WriteFile(file+".sha256", []byte(fmt.Sprintf("%x  %s\n", hash.Sum(nil), filepath.Base(file))), 0644)
}

func install(pkg metadata) error {
	tmp, err := os.MkdirTemp("", "ollacode-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	file, err := filepath.Abs(archive(pkg, host))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	args := []string{"install", "--ignore-scripts", "--offline", "--no-audit", "--no-fund", file}
	c := exec.CommandContext(ctx, "npm", args...)
	if npm := os.Getenv("npm_execpath"); npm != "" {
		c = exec.CommandContext(ctx, "node", append([]string{npm}, args...)...)
	}
	c.Dir = tmp
	if b, e := c.CombinedOutput(); e != nil {
		return fmt.Errorf("npm install: %s: %w", b, e)
	}
	cli := filepath.Join(tmp, "node_modules", pkg.Name, "bin", "ollacode"+host.ext())
	b, err := os.ReadFile(cli)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(host.binary("native"))
	if err != nil {
		return err
	}
	if !bytes.Equal(b, source) {
		return errors.New("installed binary mismatch")
	}
	shim := exec.CommandContext(ctx, filepath.Join(tmp, "node_modules", ".bin", "ollacode"), "--version")
	if runtime.GOOS == "windows" {
		shim = exec.CommandContext(ctx, os.Getenv("ComSpec"), "/d", "/c", `node_modules\.bin\ollacode.cmd --version`)
	}
	shim.Dir = tmp
	shim.Env = append(os.Environ(), "HOME="+tmp, "USERPROFILE="+tmp, "PATH=")
	if b, e := shim.CombinedOutput(); e != nil || strings.TrimSpace(string(b)) != pkg.Version {
		return fmt.Errorf("npm bin version: %s %v", b, e)
	}
	for _, test := range [][2]string{{"--version", pkg.Version}, {"--help", "team start"}, {"--help", "sandbox"}, {"update status", "자동 업데이트"}, {"update github", "GitHub"}, {"update off", "꺼짐"}, {"project-check", ""}, {"collab", "duo-mcp"}, {"queue list", "작업 없음"}, {"trust", "무시"}, {"skills", "총"}, {"skills handoff", "handoff [builtin]"}, {"skills impact", "impact [builtin]"}, {"skills prove", "prove [builtin]"}, {"usage", "기록"}} {
		cmd := exec.CommandContext(ctx, cli, strings.Fields(test[0])...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(), "HOME="+tmp, "USERPROFILE="+tmp)
		out, e := cmd.Output()
		if e != nil || !strings.Contains(string(out), test[1]) {
			return fmt.Errorf("%s: %s %v", test[0], out, e)
		}
		if test[0] == "project-check" {
			var result map[string]any
			if json.Unmarshal(out, &result) != nil || result["truncated"] != false {
				return errors.New("project-check result truncated or invalid")
			}
		}
	}
	if err = entry(cli); err != nil {
		return err
	}
	fmt.Println("PASS clean install", pkg.Version, host)
	return nil
}
