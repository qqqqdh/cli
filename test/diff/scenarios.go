package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type scenario struct {
	Name          string          `json:"name"`
	Config        *string         `json:"config,omitempty"`
	OS            string          `json:"os,omitempty"`
	Files         string          `json:"files,omitempty"`
	During        string          `json:"during,omitempty"`
	Mode          string          `json:"mode,omitempty"`
	Restricted    bool            `json:"restricted,omitempty"`
	Fast          bool            `json:"fast,omitempty"`
	Extra         bool            `json:"extra,omitempty"`
	Calls         json.RawMessage `json:"calls"`
	UnixCalls     json.RawMessage `json:"unixCalls,omitempty"`
	Answers       []row           `json:"answers,omitempty"`
	setup, change []fileOp
}
type fileOp struct {
	File, Text, Hard, Junction, Fill string
	Base64                           []byte
	Size, Lines                      int
	Readonly                         bool
}

func scenarios(dir, platform string) ([]scenario, error) {
	var all []scenario
	var sets map[string][]fileOp
	var policy scenario
	for name, target := range map[string]any{"scenarios": &all, "setup": &sets, "policy": &policy} {
		b, err := os.ReadFile(filepath.Join(dir, name+".json"))
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, target); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	for i := range 340 {
		sets["many"] = append(sets["many"], fileOp{File: fmt.Sprintf("f%d/%d.js", i%7, i), Text: "x"})
	}
	var cases []scenario
	for _, s := range all {
		if s.OS != "" && (s.OS == "windows") != (platform == "windows") {
			continue
		}
		if platform != "windows" && len(s.UnixCalls) > 0 {
			s.Calls = s.UnixCalls
		}
		if s.Extra {
			s.Calls = policy.Calls
			s.Answers = policy.Answers
		}
		s.setup, s.change = sets[s.Files], sets[s.During]
		if s.Name == "" || len(s.Calls) == 0 || s.Files != "" && len(s.setup) == 0 || s.During != "" && len(s.change) == 0 {
			return nil, fmt.Errorf("incomplete scenario %q", s.Name)
		}
		cases = append(cases, s)
	}
	return cases, nil
}

func prepare(dir string, ops []fileOp) error {
	if len(ops) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, op := range ops {
		name := filepath.FromSlash(op.File)
		switch {
		case op.Hard != "":
			err = root.Link(op.Hard, name)
		case op.Junction != "":
			if runtime.GOOS == "windows" {
				// An NTFS junction works without developer mode. Never interpolate fixture names into cmd.
				if op.Junction != "d" || name != "l" {
					return fmt.Errorf("unknown junction %q", name)
				}
				c := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "l", "d")
				c.Dir = dir
				err = c.Run()
			} else {
				err = root.Symlink(filepath.Join(dir, op.Junction), name)
			}
		case op.Readonly:
			err = root.Chmod(name, 0444)
		default:
			if err = root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return err
			}
			data := []byte(op.Text)
			switch {
			case op.Base64 != nil:
				data = op.Base64
			case op.Lines > 0:
				var lines []string
				for i := range op.Lines {
					lines = append(lines, fmt.Sprintf("줄 %d", i+1))
				}
				data = []byte(strings.Join(lines, "\n"))
			case op.Fill != "":
				data = bytes.Repeat([]byte(op.Fill), op.Size/len(op.Fill))
			}
			err = root.WriteFile(name, data, 0644)
		}
		if err != nil {
			return fmt.Errorf("fixture %s: %w", name, err)
		}
	}
	return nil
}
