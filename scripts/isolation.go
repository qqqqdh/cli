package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func checkIsolation(output string) error {
	data, ok := strings.CutPrefix(strings.TrimSpace(output), "PASS · ")
	if !ok {
		return errors.New("missing CLI isolation result")
	}
	var o struct {
		UID             int
		CWD, WriteError string
		Manifest        bool
		Git             *bool
		Internal        []bool
	}
	if err := json.Unmarshal([]byte(data), &o); err != nil {
		return err
	}
	if o.UID != 65534 || o.CWD != "/project" || !o.Manifest || o.Git == nil || *o.Git || len(o.Internal) == 0 || slices.Contains(o.Internal, false) || !slices.Contains([]string{"EROFS", "EACCES", "EPERM"}, o.WriteError) {
		return fmt.Errorf("unexpected isolation result: %+v", o)
	}
	return nil
}
func isolationCheck() error {
	cmd := exec.Command(filepath.Join("bin", "ollacode.exe"), "isolate", "scripts/testdata/isolation.mjs")
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		return err
	}
	if err = checkIsolation(string(b)); err != nil {
		return err
	}
	fmt.Println("PASS non-root, read-only snapshot, internal network only")
	return nil
}
