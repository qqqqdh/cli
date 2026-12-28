package update

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func signer(t *testing.T) (string, func([]byte) string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), func(b []byte) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b))
	}
}

func TestConfigureChannel(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "updates")
	key, _ := signer(t)
	put(t, filepath.Join(dir, "trusted.pem"), []byte(key))
	state := filepath.Join(root, "state.json")
	put(t, state, map[string]any{"active": "keep", "checked": 42})
	for _, args := range [][]string{{"github", "trusted.pem"}, {"watch", "manifest.json", "trusted.pem"}, {"off"}} {
		if _, err := Configure(root, dir, args); err != nil {
			t.Fatal(err)
		}
		s, err := readJSON(state)
		if err != nil || s.Get("active").Text() != "keep" {
			t.Fatal("lost active slot", err)
		}
		c := s.Get("channel")
		if args[0] == "off" {
			if c != nil {
				t.Fatal("channel retained")
			}
		} else if c.Get("key").Text() != key || c.Get("github").Truthy() != (args[0] == "github") {
			t.Fatal("channel mismatch")
		}
	}
	put(t, filepath.Join(dir, "trusted.pem"), []byte("invalid"))
	if _, err := Configure(root, dir, []string{"github", "trusted.pem"}); err == nil {
		t.Fatal("accepted invalid key")
	}
}

func put(t *testing.T, path string, value any) []byte {
	t.Helper()
	b, ok := value.([]byte)
	if !ok {
		var err error
		b, err = json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheckLocal(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state.json")
	file := filepath.Join(t.TempDir(), "한 글.json")
	key, sign := signer(t)
	channel := map[string]any{"file": file, "key": key}
	saved := put(t, state, map[string]any{"channel": channel, "checked": 123})
	b := []byte("fixture")
	archive := filepath.Join(filepath.Dir(file), "ollama-agent-cli-2.0.10.tgz")
	manifest := map[string]string{"version": "2.0.10", "sha256": fmt.Sprintf("%X", sha256.Sum256(b)), "signature": sign(b)}
	put(t, file, manifest)
	check := func(current, want, msg string) {
		t.Helper()
		got, err := Check(t.Context(), root, current)
		if got != want || (msg == "" && err != nil) || (msg != "" && (err == nil || !strings.Contains(err.Error(), msg))) {
			t.Fatalf("%s: %q, %v (want %q, %q)", current, got, err, want, msg)
		}
	}
	for _, v := range []string{"2.0.10", "2.00.010", "2.1.0", "3.0.1"} {
		check(v, "", "")
	}
	for _, v := range []string{"2.1.0-alpha.0", "2.0", "1000000.1.1", "1.2.3\n"} {
		check(v, "", "버전 형식 오류")
	}
	put(t, archive, b)
	check("2.0.9", "2.0.10", "")
	put(t, archive, []byte("changed"))
	check("2.0.9", "", "SHA-256 불일치")
	put(t, archive, b)
	manifest["signature"] = sign([]byte("other"))
	put(t, file, manifest)
	check("2.0.9", "", "배포 서명 오류")
	manifest["signature"] = ""
	put(t, file, manifest)
	check("2.0.9", "", "서명이 필요")
	if got, err := os.ReadFile(state); err != nil || !bytes.Equal(got, saved) {
		t.Fatal("state changed", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Fatal("update directory changed", err)
	}
	slot := "12345678-abcd-abcd-abcd-123456789abc"
	put(t, state, map[string]any{"channel": channel, "active": slot})
	put(t, filepath.Join(root, slot, "node_modules", "ollama-agent-cli", "package.json"), map[string]string{"version": "2.0.11"})
	check("2.0.9", "", "")
	put(t, state, map[string]any{"channel": channel, "active": "../escape"})
	check("2.0.9", "", "업데이트 슬롯 오류")
	put(t, state, map[string]any{"channel": map[string]any{"github": true}})
	check("2.0.9", "", "재설정")
	put(t, state, map[string]any{})
	check("2.0.9", "", "꺼짐")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Check(ctx, root, "2.0.9"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestNative(t *testing.T) {
	key, sign := signer(t)
	b := []byte("binary")
	m := map[string]string{"version": "3.0.0", "os": runtime.GOOS, "arch": runtime.GOARCH, "sha256": fmt.Sprintf("%x", sha256.Sum256(b))}
	raw, _ := json.Marshal(m)
	if v, err := VerifyNative(raw, sign(raw), key, "2.0.22", bytes.NewReader(b)); err != nil || v != "3.0.0" {
		t.Fatal(v, err)
	}
	reject := func(data []byte, sig, current string, body []byte) {
		t.Helper()
		if v, err := VerifyNative(data, sig, key, current, bytes.NewReader(body)); err == nil || v != "" {
			t.Fatalf("accepted %s: %s", data, v)
		}
	}
	reject(append(bytes.Clone(raw), ' '), sign(raw), "2.0.22", b)
	reject(raw, sign(raw), "3.0.0", b)
	reject(raw, sign(raw), "2.0.22", []byte("wrong"))
	for k, v := range map[string]string{"arch": "other", "os": "other", "version": "3.0.0-rc", "sha256": ""} {
		old := m[k]
		m[k] = v
		data, _ := json.Marshal(m)
		m[k] = old
		reject(data, sign(data), "2.0.22", b)
	}
}

// Compare with the original pure functions, never install or contact GitHub.
func TestJSParity(t *testing.T) {
	key, sign := signer(t)
	other, _ := signer(t)
	b := []byte("fixture")
	hash := fmt.Sprintf("%x", sha256.Sum256(b))
	sig := sign(b)
	auth := [][]string{
		{hash, key, sig},
		{strings.ToUpper(hash), key, sig},
		{hash, key, strings.TrimRight(sig, "=")},
		{hash, key, sig[:40] + " \n" + sig[40:]},
		{hash, key, strings.NewReplacer("+", "-", "/", "_", "=", "").Replace(sig)},
		{hash, key, ""},
		{hash, "", sig},
		{hash, "", ""},
		{hash, other, sig},
		{hash, key, "bad"},
		{strings.Repeat("0", 64), key, sig},
	}
	var releases []json.RawMessage
	var want []bool
	for _, a := range auth {
		want = append(want, authenticate(b, a[0], a[1], a[2]) == nil)
	}
	for _, change := range []struct{ from, to string }{
		{"", ""},
		{`"draft":false`, `"draft":true`},
		{`"prerelease":false`, `"prerelease":true`},
		{"v2.0.10", "v2.0.10-rc"},
		{"github.com", "example.org"},
		{"sha256:", "sha512:"},
		{hash, strings.ToUpper(hash)},
		{`"size":7`, `"size":0`},
		{`"size":7`, `"size":1.5`},
		{`"size":7`, `"size":33554432`},
		{`"size":7`, `"size":33554433`},
	} {
		data := []byte(strings.ReplaceAll(releaseJSON(b), change.from, change.to))
		releases = append(releases, data)
		_, err := selectRelease(data)
		want = append(want, err == nil)
	}
	input, err := json.Marshal(map[string]any{"auth": auth, "releases": releases})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `
 import {authenticate} from './src/update.js';
 import {selectRelease} from './src/channel.js';
 import {readFileSync} from 'node:fs';
 const {auth,releases}=JSON.parse(readFileSync(0,'utf8'));
 function ok(fn){try{fn();return true}catch{return false}}
 console.log(JSON.stringify([...auth.map(a=>ok(()=>authenticate(Buffer.from('fixture'),...a))),...releases.map(r=>ok(()=>selectRelease(r)))]));`)
	cmd.Dir = filepath.Join("..", "..")
	home := t.TempDir()
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "SystemRoot=" + os.Getenv("SystemRoot")}
	cmd.Stdin = bytes.NewReader(input)
	got, err := cmd.CombinedOutput()
	expected, _ := json.Marshal(want)
	if err != nil || !bytes.Equal(bytes.TrimSpace(got), expected) {
		t.Fatalf("JS %s (%v), Go %s", got, err, expected)
	}
}
