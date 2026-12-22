package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestJavaScriptRegexp(t *testing.T) {
	for _, c := range []struct {
		pattern, line string
		want          bool
	}{
		{`\bfoo`, "가foo", true}, {`\B가`, "가", true}, {`\w`, "가", false}, {`^\d+$`, "１２", false}, // only ASCII counts
		{`a[^]b`, "a\rb", true}, {`a.b`, "a\u2028b", false}, {`a\sb`, "a\u00a0b", true}, {`a\Sb`, "a\ufeffb", false}, {`[^\S]`, "\u3000", true},
		{`(?<=가)나`, "가나", true}, {`(.)\1`, "라라", true}, {`(?<한>a)\k<한>`, "aa", true}, {`\2(a)`, "\x02a", true},
		{`[a-z-[b]]`, "b]", true}, {`[a-z-[b]]`, "b", false}, {`a{,2}`, "a{,2}", true}, {`[]`, "a", false}, {`\Z`, "Z", true}, {`x#y z`, "x#y z", true},
	} {
		m, err := compileJS(c.pattern, false)
		if err != nil {
			t.Error(c.pattern, err)
			continue
		}
		if got, err := m(c.line); got != c.want || err != nil {
			t.Errorf("/%s/ %q = %v %v", c.pattern, c.line, got, err)
		}
	}
	for pattern, why := range map[string]string{"^*": "Nothing to repeat", "a**": "Nothing to repeat", `\b+`: "Nothing to repeat", "(?<=a)+": "Invalid quantifier",
		"(": "Unterminated group", ")": "Unmatched ')'", "[": "Unterminated character class", "(?i)a": "Invalid group", `\`: `\ at end of pattern`, "[b-a]": "Range out of order in character class"} {
		if _, err := compileJS(pattern, false); err == nil || !strings.HasSuffix(err.Error(), ": "+why) {
			t.Errorf("/%s/: %v, 기대 %s", pattern, err, why)
		}
	}
}

func TestSlowPatternStops(t *testing.T) {
	m, err := compileJS(`^(a+)+$`, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m(strings.Repeat("a", 40) + "b"); err == nil {
		t.Fatal("시간 제한이 필요합니다")
	}
}

func TestGlobStaysInside(t *testing.T) {
	dir := t.TempDir()
	cwd := filepath.Join(dir, "in")
	os.MkdirAll(filepath.Join(cwd, "a"), 0o700)
	os.WriteFile(filepath.Join(dir, "out.js"), nil, 0o600)
	os.WriteFile(filepath.Join(cwd, "a", "x.js"), nil, 0o600)
	for pattern, want := range map[string]string{"{,a}/**": "a\na/x.js", "{.,b}./*": "No files matched", "{.,a}/*.js": "a/x.js", "**/!(*.ts)": "a\na/x.js"} {
		raw, _ := json.Marshal(map[string]string{"pattern": pattern})
		p, err := Prepare("glob", cwd, raw, false)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := p.Run(t.Context()); err != nil || out.Text != want {
			t.Errorf("%s: %q %v, 기대 %q", pattern, out.Text, err, want)
		}
	}
}

// Edits planned from the same content must not overwrite each other in silence.
func TestOneOfManyEditsWins(t *testing.T) {
	dir := t.TempDir()
	for range 20 {
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte(strings.Repeat("a", 1<<20)), 0o600); err != nil {
			t.Fatal(err)
		}
		var plans []*Prepared // all made before the first one runs
		for i := range 4 {
			raw, _ := json.Marshal(map[string]string{"path": "a.txt", "content": strings.Repeat(string(rune('0'+i)), 1<<20)})
			p, err := Prepare("write_file", dir, raw, false)
			if err != nil {
				t.Fatal(err)
			}
			plans = append(plans, p)
		}
		var won atomic.Int32
		var wg sync.WaitGroup
		for _, p := range plans {
			wg.Go(func() {
				if _, err := p.Run(t.Context()); err == nil {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		if won.Load() != 1 {
			t.Fatalf("%d개가 성공했습니다", won.Load())
		}
	}
}
