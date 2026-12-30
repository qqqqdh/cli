package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/atomicfile"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// Reads HWPX text and tables and fills placeholders in an existing HWPX form
// without overwriting the original or executing embedded scripts/macros.
var hwpCommand = command{"hwp", "한글 HWPX 읽기·양식 채우기 · /hwp read 파일.hwpx | fill 양식.hwpx --data 데이터 --out 출력.hwpx", true, runHWP}

const (
	hwpUsage         = "사용법 · /hwp read 파일.hwpx | /hwp fill 양식.hwpx --data 데이터.md --out 출력.hwpx"
	hwpMaxEntries    = 500
	hwpMaxEntryBytes = 10 << 20 // 10 MiB per ZIP entry
	hwpMaxTotalBytes = 50 << 20 // 50 MiB total uncompressed
	hwpMaxRatio      = 100      // zip-bomb ratio limit above 64 KiB
	hwpRatioFloor    = 64 << 10
)

var (
	hwpOLEMagic      = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	hwpSectionRe     = regexp.MustCompile(`(?i)^contents/section(\d+)\.xml$`)
	hwpTextElemRe    = regexp.MustCompile(`(<(?:[A-Za-z_][\w.-]*:)?t(?:\s[^>]*)?>)([^<]*)(</(?:[A-Za-z_][\w.-]*:)?t>)`)
	hwpPlaceholderRe = regexp.MustCompile(`\{\{([^{}\r\n]{1,64})\}\}|\{([가-힣A-Za-z0-9_.-]{1,48})\}`)
	hwpExternalURLRe = regexp.MustCompile(`(?i)\b(https?|file|ftp)://[^\s"'<>]+`)
)

type hwpNotices struct {
	scripts     bool
	external    bool
	ole         bool
	images      bool
	headerFoot  bool
	mergedCells bool
}

func (n *hwpNotices) lines() []string {
	var out []string
	if n.scripts {
		out = append(out, "보안 알림 · 문서에 스크립트/매크로 요소가 있습니다(실행하지 않음)")
	}
	if n.external {
		out = append(out, "보안 알림 · 외부 링크가 있습니다(따라가지 않음)")
	}
	if n.ole {
		out = append(out, "보안 알림 · OLE 개체가 있습니다(실행하거나 열지 않음)")
	}
	var layout []string
	if n.images {
		layout = append(layout, "이미지")
	}
	if n.headerFoot {
		layout = append(layout, "머리말·꼬리말")
	}
	if n.mergedCells {
		layout = append(layout, "병합 셀")
	}
	if len(layout) > 0 {
		out = append(out, "서식 참고 · "+strings.Join(layout, ", ")+" 포함(보존 여부를 한글에서 확인하세요)")
	}
	return out
}

func runHWP(m *chat, _ string, arg string) (tea.Cmd, error) {
	if m.media == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	source := "ollama"
	if m.ext != nil {
		source = m.ext.source
	}
	p, err := m.media.home.Policy(source)
	if err != nil {
		return nil, err
	}
	op, rest := splitArg(strings.TrimSpace(arg))
	switch op {
	case "read":
		if p.Denied("read") || p.HasSandbox {
			return nil, errors.New("사용자 정책으로 파일 읽기가 차단돼 /hwp read 를 실행할 수 없습니다")
		}
		fileArg, err := hwpReadArg(m.media.dir, rest)
		if err != nil {
			return nil, err
		}
		target, err := hwpResolvePath(m.media.dir, fileArg, false)
		if err != nil {
			return nil, err
		}
		return m.work("hwp", func(ctx context.Context) (string, error) {
			return hwpReadReport(target)
		}), nil
	case "fill":
		if p.Denied("read") || p.Denied("write") || p.HasSandbox {
			return nil, errors.New("사용자 정책으로 파일 읽기·쓰기가 차단돼 /hwp fill 을 실행할 수 없습니다")
		}
		tmplArg, dataArg, outArg, err := hwpFillArgs(rest)
		if err != nil {
			return nil, err
		}
		tmplPath, err := hwpResolvePath(m.media.dir, tmplArg, false)
		if err != nil {
			return nil, err
		}
		dataPath, err := hwpResolvePath(m.media.dir, dataArg, false)
		if err != nil {
			return nil, err
		}
		outPath, err := hwpResolvePath(m.media.dir, outArg, true)
		if err != nil {
			return nil, err
		}
		if strings.ToLower(filepath.Ext(outPath)) != ".hwpx" {
			return nil, errors.New("출력 파일은 .hwpx 확장자로 지정하세요 · 지원하지 않는 형식은 쓰지 않습니다")
		}
		if hwpSamePath(tmplPath, outPath) {
			return nil, errors.New("원본 양식 파일은 덮어쓸 수 없습니다 · 새 --out 파일 경로를 지정하세요")
		}
		return m.work("hwp", func(ctx context.Context) (string, error) {
			if _, err := os.Stat(outPath); err == nil {
				if !m.confirmWork(ctx, "기존 HWPX 파일 덮어쓰기 · "+filepath.Base(outPath), "출력 경로: "+outPath+"\n원본 양식은 변경하지 않습니다.") {
					return "", context.Canceled
				}
			}
			return hwpFillFile(tmplPath, dataPath, outPath)
		}), nil
	default:
		return nil, errors.New(hwpUsage)
	}
}

func hwpReadArg(dir, rest string) (string, error) {
	rest = strings.TrimSpace(rest)
	tokens := hwpSplitTokens(rest)
	switch len(tokens) {
	case 0:
		return "", errors.New("사용법 · /hwp read 파일.hwpx")
	case 1:
		if strings.HasPrefix(tokens[0], "--") {
			return "", errors.New("사용법 · /hwp read 파일.hwpx")
		}
		return tokens[0], nil
	default:
		if !strings.HasPrefix(tokens[0], "--") {
			if cand, err := hwpResolvePath(dir, rest, false); err == nil {
				if _, err := os.Stat(cand); err == nil {
					return rest, nil
				}
			}
		}
		return "", errors.New("사용법 · /hwp read 파일.hwpx")
	}
}

func hwpResolvePath(dir, raw string, forWrite bool) (string, error) {
	raw = strings.Trim(strings.TrimSpace(raw), `"'`)
	if raw == "" {
		return "", errors.New("파일 경로를 지정하세요")
	}
	target := raw
	if !filepath.IsAbs(target) {
		target = filepath.Join(dir, target)
	}
	target = filepath.Clean(target)
	if forWrite {
		rel, err := filepath.Rel(filepath.Clean(dir), target)
		if err != nil || !filepath.IsLocal(rel) {
			return "", errors.New("출력 파일은 현재 작업 폴더 안의 경로만 지정할 수 있습니다")
		}
	}
	return target, nil
}

func hwpSamePath(a, b string) bool {
	if strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) {
		return true
	}
	ia, ea := os.Stat(a)
	ib, eb := os.Stat(b)
	return ea == nil && eb == nil && os.SameFile(ia, ib)
}

func hwpFillArgs(rest string) (tmpl, data, out string, err error) {
	tokens := hwpSplitTokens(rest)
	for i := 0; i < len(tokens); i++ {
		switch tokens[i] {
		case "--data":
			if i+1 >= len(tokens) {
				return "", "", "", errors.New("--data 뒤에 파일 경로를 지정하세요")
			}
			i++
			data = tokens[i]
		case "--out":
			if i+1 >= len(tokens) {
				return "", "", "", errors.New("--out 뒤에 출력 .hwpx 경로를 지정하세요")
			}
			i++
			out = tokens[i]
		default:
			if strings.HasPrefix(tokens[i], "--") {
				return "", "", "", errors.New(hwpUsage)
			}
			if tmpl != "" {
				return "", "", "", errors.New(hwpUsage)
			}
			tmpl = tokens[i]
		}
	}
	if tmpl == "" || data == "" || out == "" {
		return "", "", "", errors.New(hwpUsage)
	}
	return tmpl, data, out, nil
}

// hwpSplitTokens splits space-separated arguments while keeping quoted paths intact.
func hwpSplitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	inTok := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inTok = true
		case r == ' ' || r == '\t':
			if inTok {
				out = append(out, cur.String())
				cur.Reset()
				inTok = false
			}
		default:
			cur.WriteRune(r)
			inTok = true
		}
	}
	if inTok {
		out = append(out, cur.String())
	}
	return out
}

func hwpCheckContainer(filePath string) error {
	info, err := os.Lstat(filePath)
	if err != nil {
		return fmt.Errorf("파일을 찾을 수 없습니다 · %s", filepath.Base(filePath))
	}
	if !info.Mode().IsRegular() {
		return errors.New("일반 파일만 처리할 수 있습니다")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 8)
	n, _ := io.ReadFull(f, head)
	if n >= len(hwpOLEMagic) && bytes.Equal(head[:len(hwpOLEMagic)], hwpOLEMagic) {
		return errors.New("구형 바이너리 HWP 형식은 아직 지원하지 않습니다 · HWPX(.hwpx)로 변환한 뒤 다시 시도하세요")
	}
	if n < 2 || head[0] != 'P' || head[1] != 'K' {
		return errors.New("유효한 HWPX(ZIP) 파일이 아닙니다")
	}
	return nil
}

func hwpValidateZipEntry(f *zip.File) error {
	name := f.Name
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || strings.Contains(name, `\`) {
		return fmt.Errorf("안전하지 않은 ZIP 경로를 거부했습니다 · %s", name)
	}
	if len(name) >= 2 && name[1] == ':' {
		return fmt.Errorf("안전하지 않은 ZIP 경로를 거부했습니다 · %s", name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return fmt.Errorf("상위 경로 탈출 항목을 거부했습니다 · %s", name)
		}
	}
	cleaned := path.Clean(name)
	if strings.HasPrefix(cleaned, "../") || cleaned == ".." || strings.HasPrefix(cleaned, "/") {
		return fmt.Errorf("안전하지 않은 ZIP 경로를 거부했습니다 · %s", name)
	}
	if f.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("심볼릭 링크 항목을 거부했습니다 · %s", name)
	}
	if f.UncompressedSize64 > hwpMaxEntryBytes {
		return fmt.Errorf("항목 크기가 상한(%d MiB)을 초과했습니다 · %s", hwpMaxEntryBytes>>20, name)
	}
	if f.UncompressedSize64 > hwpRatioFloor && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > hwpMaxRatio {
		return fmt.Errorf("압축률 상한을 초과해 압축 폭탄으로 의심됩니다 · %s", name)
	}
	return nil
}

func hwpReadZipEntry(f *zip.File, total *int64) ([]byte, error) {
	if err := hwpValidateZipEntry(f); err != nil {
		return nil, err
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, hwpMaxEntryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > hwpMaxEntryBytes {
		return nil, fmt.Errorf("항목 크기가 상한(%d MiB)을 초과했습니다 · %s", hwpMaxEntryBytes>>20, f.Name)
	}
	*total += int64(len(data))
	if *total > hwpMaxTotalBytes {
		return nil, fmt.Errorf("전체 해제 크기가 상한(%d MiB)을 초과했습니다", hwpMaxTotalBytes>>20)
	}
	if uint64(len(data)) > hwpRatioFloor && f.CompressedSize64 > 0 && uint64(len(data))/f.CompressedSize64 > hwpMaxRatio {
		return nil, fmt.Errorf("압축률 상한을 초과해 압축 폭탄으로 의심됩니다 · %s", f.Name)
	}
	return data, nil
}

func hwpInspectEntryName(name string, notices *hwpNotices) {
	low := strings.ToLower(name)
	ext := path.Ext(low)
	if strings.HasPrefix(low, "scripts/") || ext == ".js" || ext == ".vbs" || ext == ".macro" {
		notices.scripts = true
	}
	if ext == ".ole" || strings.Contains(low, "oleobject") {
		notices.ole = true
	}
	if strings.HasPrefix(low, "bindata/") && (ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".bmp" || ext == ".svg" || ext == ".wmf" || ext == ".emf") {
		notices.images = true
	}
}

type hwpSectionEntry struct {
	index int
	name  string
	data  []byte
}

type hwpParsedSection struct {
	paragraphs []string
	tables     [][][]string
}

func hwpParseSectionXML(data []byte, notices *hwpNotices) (hwpParsedSection, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Entity = map[string]string{}
	var out hwpParsedSection
	var (
		inTable, inRow, inCell, inPara, inText, inHeaderFoot int
		curPara                                              strings.Builder
		curCell                                              strings.Builder
		curRow                                               []string
		curTable                                             [][]string
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, fmt.Errorf("HWPX 본문 XML 해석 실패 · %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := strings.ToLower(t.Name.Local)
			for _, a := range t.Attr {
				if hwpExternalURLRe.MatchString(a.Value) {
					aname := strings.ToLower(a.Name.Local)
					if aname == "href" || aname == "url" || aname == "target" || aname == "src" || aname == "link" {
						notices.external = true
					}
				}
			}
			switch local {
			case "script", "macro":
				notices.scripts = true
			case "ole", "oleobject":
				notices.ole = true
			case "pic", "img", "picture":
				notices.images = true
			case "header", "footer":
				notices.headerFoot = true
				inHeaderFoot++
			case "cellspan":
				for _, a := range t.Attr {
					aname := strings.ToLower(a.Name.Local)
					if aname == "colspan" || aname == "rowspan" {
						if n, err := strconv.Atoi(a.Value); err == nil && n > 1 {
							notices.mergedCells = true
						}
					}
				}
			case "tbl":
				inTable++
				if inTable == 1 {
					curTable = nil
				}
			case "tr":
				if inTable == 1 {
					inRow++
					curRow = nil
				}
			case "tc":
				if inTable == 1 && inRow > 0 {
					inCell++
					curCell.Reset()
				}
			case "p":
				if inHeaderFoot > 0 {
					break
				}
				inPara++
				if inTable == 0 && inPara == 1 {
					curPara.Reset()
				}
			case "t":
				inText++
			}
		case xml.EndElement:
			local := strings.ToLower(t.Name.Local)
			switch local {
			case "header", "footer":
				if inHeaderFoot > 0 {
					inHeaderFoot--
				}
			case "t":
				if inText > 0 {
					inText--
				}
			case "p":
				if inHeaderFoot > 0 {
					break
				}
				if inTable == 0 && inPara == 1 {
					if s := strings.TrimSpace(curPara.String()); s != "" {
						out.paragraphs = append(out.paragraphs, s)
					}
				} else if inCell > 0 && curCell.Len() > 0 {
					curCell.WriteString(" ")
				}
				if inPara > 0 {
					inPara--
				}
			case "tc":
				if inTable == 1 && inCell > 0 {
					inCell--
					if inCell == 0 {
						curRow = append(curRow, strings.TrimSpace(curCell.String()))
					}
				}
			case "tr":
				if inTable == 1 && inRow > 0 {
					inRow--
					if len(curRow) > 0 {
						curTable = append(curTable, curRow)
					}
				}
			case "tbl":
				if inTable > 0 {
					inTable--
					if inTable == 0 && len(curTable) > 0 {
						out.tables = append(out.tables, curTable)
					}
				}
			}
		case xml.CharData:
			if inText > 0 {
				s := string(t)
				if inCell > 0 {
					curCell.WriteString(s)
				} else if inPara > 0 && inTable == 0 {
					curPara.WriteString(s)
				}
			}
		}
	}
	return out, nil
}

func hwpLoadSections(zr *zip.Reader) ([]hwpSectionEntry, hwpNotices, error) {
	if len(zr.File) > hwpMaxEntries {
		return nil, hwpNotices{}, fmt.Errorf("ZIP 항목 수가 상한(%d개)을 초과했습니다", hwpMaxEntries)
	}
	var sections []hwpSectionEntry
	var notices hwpNotices
	var total int64
	for _, f := range zr.File {
		if err := hwpValidateZipEntry(f); err != nil {
			return nil, notices, err
		}
		hwpInspectEntryName(f.Name, &notices)
		m := hwpSectionRe.FindStringSubmatch(f.Name)
		if m == nil {
			// Still account for uncompressed metadata size against bomb limit.
			total += int64(f.UncompressedSize64)
			if total > hwpMaxTotalBytes {
				return nil, notices, fmt.Errorf("전체 해제 크기가 상한(%d MiB)을 초과했습니다", hwpMaxTotalBytes>>20)
			}
			continue
		}
		data, err := hwpReadZipEntry(f, &total)
		if err != nil {
			return nil, notices, err
		}
		idx, _ := strconv.Atoi(m[1])
		sections = append(sections, hwpSectionEntry{index: idx, name: f.Name, data: data})
	}
	if len(sections) == 0 {
		return nil, notices, errors.New("HWPX 본문(Contents/section*.xml)을 찾지 못했습니다")
	}
	slices.SortFunc(sections, func(a, b hwpSectionEntry) int { return a.index - b.index })
	return sections, notices, nil
}

func hwpReadReport(filePath string) (string, error) {
	if err := hwpCheckContainer(filePath); err != nil {
		return "", err
	}
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return "", fmt.Errorf("HWPX 열기 실패 · %w", err)
	}
	defer zr.Close()
	sections, notices, err := hwpLoadSections(&zr.Reader)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HWPX 읽기 · %s · 구역 %d개\n", filepath.Base(filePath), len(sections))
	paraCount, tableCount := 0, 0
	for i, sec := range sections {
		parsed, err := hwpParseSectionXML(sec.data, &notices)
		if err != nil {
			return "", err
		}
		if len(sections) > 1 {
			fmt.Fprintf(&b, "\n[구역 %d · %s]\n", i+1, sec.name)
		}
		for _, p := range parsed.paragraphs {
			paraCount++
			b.WriteString(p + "\n")
		}
		for _, tbl := range parsed.tables {
			tableCount++
			fmt.Fprintf(&b, "\n[표 %d]\n", tableCount)
			for _, row := range tbl {
				cells := make([]string, len(row))
				for j, c := range row {
					cells[j] = strings.ReplaceAll(c, "|", `\|`)
				}
				b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
			}
		}
	}
	fmt.Fprintf(&b, "\n요약 · 문단 %d개 · 표 %d개\n", paraCount, tableCount)
	for _, line := range notices.lines() {
		b.WriteString(line + "\n")
	}
	b.WriteString("원본 파일은 수정하지 않았습니다.")
	return b.String(), nil
}

// hwpParseData loads key/value pairs from JSON or Markdown (bullets, key: value,
// headings, or two-column Markdown tables).
func hwpParseData(filePath string) (map[string]string, error) {
	info, err := os.Lstat(filePath)
	if err != nil {
		return nil, fmt.Errorf("데이터 파일을 찾을 수 없습니다 · %s", filepath.Base(filePath))
	}
	if !info.Mode().IsRegular() || info.Size() > hwpMaxEntryBytes {
		return nil, errors.New("데이터 파일이 일반 파일이 아니거나 크기 상한을 초과했습니다")
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	values := map[string]string{}
	if strings.EqualFold(filepath.Ext(filePath), ".json") {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("JSON 데이터 해석 실패 · %w", err)
		}
		for k, v := range m {
			k = strings.TrimSpace(k)
			if k != "" {
				values[k] = fmt.Sprint(v)
			}
		}
		if len(values) == 0 {
			return nil, errors.New("데이터 파일에 채울 항목이 없습니다")
		}
		return values, nil
	}
	// Markdown / text format:
	// 1. "| 키 | 값 |" two-column table rows
	// 2. "- 키: 값" or "키: 값" lines
	// 3. "## 키" heading followed by body lines
	var sectionKey string
	var sectionLines []string
	flushSection := func() {
		if sectionKey != "" {
			if body := strings.TrimSpace(strings.Join(sectionLines, "\n")); body != "" {
				values[sectionKey] = body
			}
		}
		sectionKey = ""
		sectionLines = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			flushSection()
			sectionKey = strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			continue
		}
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			parts := strings.Split(strings.Trim(trimmed, "|"), "|")
			if len(parts) >= 2 {
				k := strings.TrimSpace(parts[0])
				v := strings.TrimSpace(parts[1])
				if k != "" && !strings.HasPrefix(k, "---") && !strings.EqualFold(k, "key") && k != "항목" && k != "키" {
					values[k] = v
				}
			}
			continue
		}
		candidate := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trimmed, "- "), "* "))
		if sectionKey == "" {
			if k, v, ok := strings.Cut(candidate, ":"); ok {
				k, v = strings.TrimSpace(k), strings.TrimSpace(v)
				if k != "" && v != "" {
					values[k] = v
				}
			}
			continue
		}
		sectionLines = append(sectionLines, line)
	}
	flushSection()
	if len(values) == 0 {
		return nil, errors.New("데이터 파일에서 채울 항목을 찾지 못했습니다 · '키: 값', Markdown 표 또는 JSON을 사용하세요")
	}
	return values, nil
}

// hwpReplaceSection replaces {{key}} and {key} placeholders only inside XML
// text runs (<hp:t>...</hp:t>) while keeping every tag, namespace and style
// byte-for-byte intact.
func hwpReplaceSection(data []byte, values map[string]string, replaced map[string]int, remaining map[string]bool) ([]byte, error) {
	out := hwpTextElemRe.ReplaceAllFunc(data, func(match []byte) []byte {
		sub := hwpTextElemRe.FindSubmatch(match)
		if len(sub) != 4 {
			return match
		}
		body := string(sub[2])
		updated := hwpPlaceholderRe.ReplaceAllStringFunc(body, func(tok string) string {
			g := hwpPlaceholderRe.FindStringSubmatch(tok)
			key := g[1]
			if key == "" {
				key = g[2]
			}
			key = strings.TrimSpace(key)
			val, ok := values[key]
			if !ok {
				if g[1] != "" {
					remaining[key] = true
				}
				return tok
			}
			replaced[key]++
			var esc bytes.Buffer
			_ = xml.EscapeText(&esc, []byte(val))
			return esc.String()
		})
		if updated == body {
			return match
		}
		var buf bytes.Buffer
		buf.Write(sub[1])
		buf.WriteString(updated)
		buf.Write(sub[3])
		return buf.Bytes()
	})
	// Prove the modified section is still well-formed XML.
	var check hwpNotices
	if _, err := hwpParseSectionXML(out, &check); err != nil {
		return nil, fmt.Errorf("채우기 후 XML 검증 실패 · %w", err)
	}
	return out, nil
}

func hwpFillFile(tmplPath, dataPath, outPath string) (string, error) {
	if err := hwpCheckContainer(tmplPath); err != nil {
		return "", err
	}
	values, err := hwpParseData(dataPath)
	if err != nil {
		return "", err
	}
	zr, err := zip.OpenReader(tmplPath)
	if err != nil {
		return "", fmt.Errorf("HWPX 양식 열기 실패 · %w", err)
	}
	defer zr.Close()
	if len(zr.File) > hwpMaxEntries {
		return "", fmt.Errorf("ZIP 항목 수가 상한(%d개)을 초과했습니다", hwpMaxEntries)
	}
	var notices hwpNotices
	var total int64
	replaced := map[string]int{}
	remaining := map[string]bool{}
	sectionCount := 0

	var outBuf bytes.Buffer
	zw := zip.NewWriter(&outBuf)
	for _, f := range zr.File {
		hwpInspectEntryName(f.Name, &notices)
		raw, err := hwpReadZipEntry(f, &total)
		if err != nil {
			_ = zw.Close()
			return "", err
		}
		if hwpSectionRe.MatchString(f.Name) {
			sectionCount++
			if _, err := hwpParseSectionXML(raw, &notices); err != nil {
				_ = zw.Close()
				return "", err
			}
			raw, err = hwpReplaceSection(raw, values, replaced, remaining)
			if err != nil {
				_ = zw.Close()
				return "", err
			}
		}
		hdr := f.FileHeader
		hdr.UncompressedSize64 = uint64(len(raw))
		if hdr.Method == 0 {
			hdr.Method = zip.Store
		} else {
			hdr.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			_ = zw.Close()
			return "", err
		}
		if _, err := w.Write(raw); err != nil {
			_ = zw.Close()
			return "", err
		}
	}
	if sectionCount == 0 {
		_ = zw.Close()
		return "", errors.New("HWPX 본문(Contents/section*.xml)을 찾지 못했습니다")
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if err := atomicfile.Write(outPath, outBuf.Bytes(), 0o600); err != nil {
		return "", err
	}
	var unused []string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		if replaced[k] == 0 {
			unused = append(unused, k)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HWPX 양식 채우기 완료 · %s → %s\n", filepath.Base(tmplPath), filepath.Base(outPath))
	if len(replaced) == 0 {
		b.WriteString("채운 항목 · 없음(양식에 일치하는 {{키}} 또는 {키} 자리가 없었습니다)\n")
	} else {
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(replaced)) {
			parts = append(parts, fmt.Sprintf("%s(%d회)", k, replaced[k]))
		}
		b.WriteString("채운 항목 · " + strings.Join(parts, ", ") + "\n")
	}
	if len(unused) > 0 {
		b.WriteString("사용하지 않은 데이터 · " + strings.Join(unused, ", ") + "\n")
	}
	if len(remaining) > 0 {
		b.WriteString("남은 자리표시자 · " + strings.Join(slices.Sorted(maps.Keys(remaining)), ", ") + "\n")
	}
	for _, line := range notices.lines() {
		b.WriteString(line + "\n")
	}
	b.WriteString("원본 파일은 유지되었습니다 · 한글에서 결과 파일과 보존 서식을 확인하세요.")
	return b.String(), nil
}
