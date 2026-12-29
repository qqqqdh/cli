package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

// Only a dedicated transient fixture may opt into desktop interaction.
func TestFixtureWindow(t *testing.T) {
	title := os.Getenv("OLLACODE_TEST_FIXTURE")
	if !strings.HasPrefix(title, "Ollacode-test-") || len(title) != 50 {
		t.Skip("requires a disposable WPF fixture")
	}
	run := func(r Request) Result {
		t.Helper()
		res, e := Run(context.Background(), r)
		if e != nil {
			t.Fatal(r.Action, e)
		}
		return res
	}
	find := func(s string) string {
		var wins []window
		if e := json.Unmarshal([]byte(run(Request{Action: "windows"}).Text), &wins); e != nil {
			t.Fatal(e)
		}
		for _, v := range wins {
			if v.Title == s {
				return v.Token
			}
		}
		return ""
	}
	w := find(title)
	if w == "" {
		t.Fatal("missing fixture")
	}
	inspect := func() map[string]string {
		var v struct{ Controls []control }
		if e := json.Unmarshal([]byte(run(Request{Action: "inspect", Window: w}).Text), &v); e != nil {
			t.Fatal(e)
		}
		tokens := map[string]string{}
		for _, c := range v.Controls {
			if c.Token != "" {
				tokens[c.Label] = c.Token
			}
		}
		if tokens["TestButton"] == "" || tokens["TestInput"] == "" || tokens["HiddenSecret"] != "" {
			t.Fatalf("unexpected controls (%d)", len(v.Controls))
		}
		return tokens
	}
	tokens := inspect()
	screen := run(Request{Action: "screenshot", Window: w})
	if _, e := png.Decode(bytes.NewReader(screen.PNG)); e != nil {
		t.Fatal(e)
	}
	text := "한글"
	run(Request{Action: "set", Window: w, Control: tokens["TestInput"], Text: &text})
	r := Request{Action: "invoke", Window: w, Control: inspect()["TestButton"]}
	run(r)
	time.Sleep(300 * time.Millisecond)
	if find(title+"-"+text) == "" {
		t.Fatal("input was not confirmed")
	}
	if _, err := Run(context.Background(), r); err == nil {
		t.Fatal("accepted stale token")
	}
}
