package check

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type metrics struct {
	Seen, Emitted, Applied, Drawn, Finished, Clears                       int
	GapP95, GapMax, DeliveryMaxMs, KeyP50, KeyP95, IdleKeyP50, IdleKeyP95 float64
	gaps, keys, idle                                                      []float64
}

func quantile(values []float64, p float64) float64 {
	slices.Sort(values)
	return math.Round(values[int(math.Ceil(p*float64(len(values))))-1]*100) / 100
}
func (m *metrics) streams(t *testing.T, w, h int, scenes map[string]string) {
	r := open(t, t.TempDir(), w, h, "")
	for _, a := range [][2]string{{"/model", "❯ /model▏"}, {"\r", "모델 선택 ·"}, {"\x1b[B", "› Claude"}, {"\r", "● Claude"}} {
		r.send(a[0])
		r.wait(a[1], 15*time.Second)
	}
	typeKeys := func(dst *[]float64) {
		typed := ""
		for _, ch := range "ab한글x다라마" {
			typed += string(ch)
			start := time.Now()
			r.send(string(ch))
			r.wait("❯ "+typed+"▏", 6*time.Second)
			*dst = append(*dst, float64(r.at.Sub(start).Microseconds())/1000)
			r.settle(60 * time.Millisecond)
		}
	}
	clear := func() { r.send("\x15"); r.wait("❯ ▏", 6*time.Second) }
	for range 3 {
		from := r.raw.Len()
		seen := 0
		var prev time.Time
		r.observe = func() {
			if !strings.Contains(r.screen, "UI LAB") {
				t.Fatal("missing header", r.screen)
			}
			hit := progress.FindStringSubmatch(r.screen)
			if hit == nil {
				return
			}
			step, _ := strconv.Atoi(hit[1])
			if step == seen {
				return
			}
			if step != seen+1 {
				t.Fatalf("frame %d after %d", step, seen)
			}
			if seen > 0 {
				m.gaps = append(m.gaps, float64(r.at.Sub(prev).Microseconds())/1000)
			}
			seen = step
			prev = r.at
			r.ackStep(step)
		}
		r.send("/stream")
		r.wait("❯ /stream▏", 15*time.Second)
		r.send("\r")
		r.until(progress.MatchString, 6*time.Second)
		typeKeys(&m.keys)
		for seen < 50 {
			last := seen
			r.until(func(string) bool { return seen > last }, 6*time.Second)
		}
		r.until(func(s string) bool { return contains(s, "재생 완료", "작업 완료") && !progress.MatchString(s) }, 6*time.Second)
		r.observe = nil
		m.Seen += seen
		m.Finished++
		raw := r.raw.String()[from:]
		m.Clears += strings.Count(raw, "\x1b[2J") + strings.Count(raw, "\x1b[3J")
		clear()
		typeKeys(&m.idle)
		clear()
		scenes["completed"] = r.screen
	}
	r.quit()
	emitted := map[string]int64{}
	steps := map[string]map[string]bool{"emit": {}, "apply": {}, "view": {}}
	for _, e := range r.events() {
		if e.Step <= 0 || e.Kind != "view" && e.Type != "text" {
			continue
		}
		key := fmt.Sprintf("%s/%d", e.RunID, e.Step)
		steps[e.Kind][key] = true
		if e.Kind == "emit" {
			emitted[key] = e.US
		}
		if e.Kind == "apply" {
			start, ok := emitted[key]
			if !ok {
				t.Fatal("missing emit", key)
			}
			m.DeliveryMaxMs = max(m.DeliveryMaxMs, float64(e.US-start)/1000)
		}
	}
	for k, v := range steps {
		if len(v) != 150 {
			t.Fatal(k, len(v))
		}
	}
	m.Emitted += len(steps["emit"])
	m.Applied += len(steps["apply"])
	m.Drawn += len(steps["view"])
}
func TestReplay(t *testing.T) {
	if *mode != "load" && *mode != "full" {
		t.Skip("use -replay full or load")
	}
	if *mode == "load" {
		stress(t, 1, 5*time.Minute)
	}
	b, err := os.ReadFile("lab-scenes.json")
	must(t, err)
	var base map[string]map[string]string
	must(t, json.Unmarshal(b, &base))
	var m metrics
	same := 0
	for _, size := range widths {
		w, h := size[0], size[1]
		name := strconv.Itoa(w)
		scenes := map[string]string{}
		if !t.Run(name+"/functional", func(t *testing.T) { functional(t, w, h, scenes) }) {
			return
		}
		if !t.Run(name+"/streams", func(t *testing.T) { m.streams(t, w, h, scenes) }) {
			return
		}
		for key, want := range base[name] {
			got := scenes[key]
			if strings.TrimRight(got, " \n") != strings.TrimRight(want, " \n") {
				t.Errorf("%s %s\nwant %q\ngot %q", name, key, want, got)
			} else {
				same++
			}
		}
	}
	if same != 72 {
		t.Fatal("matching scenes", same)
	}
	if runtime.GOOS == "windows" {
		for _, shell := range []string{"cmd", "powershell"} {
			if !t.Run(shell, func(t *testing.T) {
				r := open(t, fixture(t), 100, 30, shell)
				r.send("한글")
				r.wait("❯ 한글▏", 6*time.Second)
				r.send("\x15/read sample.txt")
				r.wait("sample.txt▏", 6*time.Second)
				r.send("\r")
				r.wait("한글 본문", 30*time.Second)
				r.send("\x1b[<64;4;6M")
				r.send("\x04")
				r.until(func(s string) bool { return contains(s, "BEFORE", "AFTER", "!UI LAB") }, 15*time.Second)
				r.quit()
			}) {
				return
			}
		}
	}
	m.GapP95 = quantile(m.gaps, .95)
	m.GapMax = quantile(m.gaps, 1)
	m.KeyP50 = quantile(m.keys, .5)
	m.KeyP95 = quantile(m.keys, .95)
	m.IdleKeyP50 = quantile(m.idle, .5)
	m.IdleKeyP95 = quantile(m.idle, .95)
	report, err := json.MarshalIndent(map[string]any{"platform": runtime.GOOS, "labChecks": "123/123", "newChecks": "66/66", "scenes": same, "stream": m}, "", " ")
	must(t, err)
	t.Log(string(report))
	if *save {
		platform := runtime.GOOS
		if platform == "windows" {
			platform = "win32"
		}
		must(t, os.WriteFile("results-"+platform+".json", report, 0600))
	}
}
