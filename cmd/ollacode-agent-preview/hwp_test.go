package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestHWPX(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

const sampleSectionXML = `<?xml version="1.0" encoding="UTF-8"?>
<hs:sec xmlns:hs="http://www.hancom.co.kr/hwpml/2011/section" xmlns:hp="http://www.hancom.co.kr/hwpml/2011/paragraph">
  <hp:p><hp:run><hp:t>제목: {{제목}}</hp:t></hp:run></hp:p>
  <hp:p><hp:run><hp:t>작성자: {작성자}</hp:t></hp:run></hp:p>
  <hp:tbl>
    <hp:tr>
      <hp:tc><hp:cellSpan colSpan="2" rowSpan="1"/><hp:p><hp:run><hp:t>항목</hp:t></hp:run></hp:p></hp:tc>
      <hp:tc><hp:p><hp:run><hp:t>{{내용}}</hp:t></hp:run></hp:p></hp:tc>
    </hp:tr>
  </hp:tbl>
  <hp:header><hp:p><hp:run><hp:t>머리말</hp:t></hp:run></hp:p></hp:header>
</hs:sec>`

func TestHWPReadAndFill(t *testing.T) {
	m := nativeChat(t)
	dir := m.media.dir
	tmpl := filepath.Join(dir, "과제양식.hwpx")
	writeTestHWPX(t, tmpl, map[string][]byte{
		"mimetype":              []byte("application/hwp+zip"),
		"Contents/section0.xml": []byte(sampleSectionXML),
		"BinData/logo.png":      []byte{0x89, 'P', 'N', 'G'},
	})
	origBytes, err := os.ReadFile(tmpl)
	if err != nil {
		t.Fatal(err)
	}

	got := nativeRun(t, m, `/hwp read 과제양식.hwpx`)
	for _, want := range []string{"제목: {{제목}}", "작성자: {작성자}", "| 항목 | {{내용}} |", "문단 2개 · 표 1개", "이미지", "머리말·꼬리말", "병합 셀", "원본 파일은 수정하지 않았습니다"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}

	// Quoted and unquoted filenames with spaces (#75).
	spaced := filepath.Join(dir, "과제 양식.hwpx")
	writeTestHWPX(t, spaced, map[string][]byte{
		"mimetype":              []byte("application/hwp+zip"),
		"Contents/section0.xml": []byte(sampleSectionXML),
	})
	for _, cmd := range []string{`/hwp read "과제 양식.hwpx"`, `/hwp read 과제 양식.hwpx`} {
		if out := nativeRun(t, m, cmd); !strings.Contains(out, "제목: {{제목}}") {
			t.Fatalf("%s failed:\n%s", cmd, out)
		}
	}

	dataFile := filepath.Join(dir, "과제내용.md")
	dataBody := "- 제목: 1차 보고서 <초안> & 검토\n- 작성자: 홍길동\n| 내용 | 정상 입력 완료 |\n- 미사용: 값\n"
	if err := os.WriteFile(dataFile, []byte(dataBody), 0o600); err != nil {
		t.Fatal(err)
	}
	fillOut := nativeRun(t, m, `/hwp fill 과제양식.hwpx --data 과제내용.md --out 과제제출본.hwpx`)
	for _, want := range []string{"양식 채우기 완료", "제목(1회)", "작성자(1회)", "내용(1회)", "사용하지 않은 데이터 · 미사용", "원본 파일은 유지되었습니다"} {
		if !strings.Contains(fillOut, want) {
			t.Fatalf("missing %q in:\n%s", want, fillOut)
		}
	}
	// Original file must remain byte-for-byte identical.
	afterOrig, err := os.ReadFile(tmpl)
	if err != nil || !bytes.Equal(origBytes, afterOrig) {
		t.Fatal("original template modified")
	}
	// Filled document must be readable and have XML-escaped special chars decoded back.
	readFilled := nativeRun(t, m, `/hwp read 과제제출본.hwpx`)
	for _, want := range []string{"제목: 1차 보고서 <초안> & 검토", "작성자: 홍길동", "| 항목 | 정상 입력 완료 |"} {
		if !strings.Contains(readFilled, want) {
			t.Fatalf("filled doc missing %q:\n%s", want, readFilled)
		}
	}
	// Refuses overwriting the template itself.
	if _, err := m.dispatch(`/hwp fill 과제양식.hwpx --data 과제내용.md --out 과제양식.hwpx`); err == nil || !strings.Contains(err.Error(), "덮어쓸 수 없습니다") {
		t.Fatalf("allowed overwriting template: %v", err)
	}
	// Refuses writing outside workspace.
	if _, err := m.dispatch(`/hwp fill 과제양식.hwpx --data 과제내용.md --out ../escape.hwpx`); err == nil || !strings.Contains(err.Error(), "작업 폴더 안") {
		t.Fatalf("allowed write outside workspace: %v", err)
	}
	// Refuses unsupported output extension.
	if _, err := m.dispatch(`/hwp fill 과제양식.hwpx --data 과제내용.md --out 과제제출본.hwp`); err == nil || !strings.Contains(err.Error(), ".hwpx") {
		t.Fatalf("allowed non-hwpx output: %v", err)
	}
}

func TestHWPSecurityGuards(t *testing.T) {
	dir := t.TempDir()

	// 1. Legacy binary HWP (OLE magic) is cleanly refused without modification.
	legacy := filepath.Join(dir, "legacy.hwp")
	if err := os.WriteFile(legacy, append(hwpOLEMagic, []byte("HWP Document File")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := hwpReadReport(legacy); err == nil || !strings.Contains(err.Error(), "구형 바이너리 HWP") {
		t.Fatalf("legacy HWP not rejected cleanly: %v", err)
	}

	// 2. Zip-slip traversal entry is rejected.
	slip := filepath.Join(dir, "slip.hwpx")
	writeTestHWPX(t, slip, map[string][]byte{
		"../evil.txt":           []byte("pwn"),
		"Contents/section0.xml": []byte(sampleSectionXML),
	})
	if _, err := hwpReadReport(slip); err == nil || !strings.Contains(err.Error(), "탈출") {
		t.Fatalf("zip-slip not rejected: %v", err)
	}

	// 3. Zip-bomb (high compression ratio) is rejected.
	bomb := filepath.Join(dir, "bomb.hwpx")
	writeTestHWPX(t, bomb, map[string][]byte{
		"Contents/section0.xml": bytes.Repeat([]byte("A"), 200<<10),
	})
	if _, err := hwpReadReport(bomb); err == nil || !strings.Contains(err.Error(), "압축 폭탄") {
		t.Fatalf("zip-bomb not rejected: %v", err)
	}

	// 4. Scripts, external links, and OLE objects are reported and never executed/followed.
	risky := filepath.Join(dir, "risky.hwpx")
	writeTestHWPX(t, risky, map[string][]byte{
		"Scripts/auto.js":       []byte("alert(1)"),
		"BinData/embed.ole":     []byte("ole"),
		"Contents/section0.xml": []byte(`<?xml version="1.0"?><hs:sec xmlns:hs="http://h" xmlns:hp="http://p"><hp:p><hp:run><hp:t>본문</hp:t></hp:run></hp:p><hp:hyperlink href="https://example.invalid/track"/></hs:sec>`),
	})
	report, err := hwpReadReport(risky)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"스크립트/매크로", "외부 링크", "OLE 개체"} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing security notice %q:\n%s", want, report)
		}
	}
}
