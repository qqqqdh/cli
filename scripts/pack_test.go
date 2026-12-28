package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPackTargets(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("OLLACODE_ARTIFACTS", "out")
	pkg := metadata{Name: "demo", Version: "1.0.0"}
	if err := os.Mkdir("bin", 0755); err != nil {
		t.Fatal(err)
	}
	for _, p := range platforms {
		t.Run(p.String(), func(t *testing.T) {
			file := p.binary("native")
			if err := os.WriteFile(file, []byte("wrong"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := pack(pkg, p); err == nil {
				t.Fatal("missing version accepted")
			}
			if err := os.WriteFile(file, []byte(pkg.Version), 0755); err != nil {
				t.Fatal(err)
			}
			if err := pack(pkg, p); err != nil {
				t.Fatal(err)
			}
			tgz := archive(pkg, p)
			data, err := os.ReadFile(tgz)
			if err != nil {
				t.Fatal(err)
			}
			sum, err := os.ReadFile(tgz + ".sha256")
			if err != nil || string(sum) != fmt.Sprintf("%x  %s\n", sha256.Sum256(data), filepath.Base(tgz)) {
				t.Fatal("digest mismatch", err)
			}
			f, err := os.Open(tgz)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			z, err := gzip.NewReader(f)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			tr := tar.NewReader(z)
			h, err := tr.Next()
			if err != nil || h.Name != "package/package.json" {
				t.Fatal("missing metadata", err)
			}
			var m struct {
				OS, CPU []string
				Bin     map[string]string
			}
			if err = json.NewDecoder(tr).Decode(&m); err != nil {
				t.Fatal(err)
			}
			bin := "bin/ollacode" + p.ext()
			if fmt.Sprint(m.OS) != "["+p.npmOS()+"]" || fmt.Sprint(m.CPU) != "["+p.cpu()+"]" || m.Bin["ollacode"] != bin {
				t.Fatal(m)
			}
			h, err = tr.Next()
			if err != nil || h.Name != "package/"+bin || h.Mode != 0755 {
				t.Fatal("missing executable", err)
			}
			if _, err = tr.Next(); err != io.EOF {
				t.Fatal("unexpected package entry", err)
			}
		})
	}
}
