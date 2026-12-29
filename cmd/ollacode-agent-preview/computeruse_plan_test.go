package main

import (
	"context"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/computeruse"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestDesktopPlanSafety(t *testing.T) {
	for _, raw := range []string{
		`{"window":"Editor","actions":[{"action":"click","x":3,"y":5}]}`,
		`{"window":"Editor","actions":[{"action":"key","text":"ctrl+a"}]}`,
		`{"window":"Editor","actions":[{"action":"set","control":"Name","text":"ok"},{"action":"invoke","control":""}]}`,
		`{"window":"Editor","actions":[{"action":"set","control":"Name","text":"ok","window":"other"}]}`,
	} {
		if _, err := decodeDesktopPlan(raw, false); err == nil {
			t.Fatal(raw)
		}
	}
	if _, err := matchWindow(`[{"title":"Editor A"},{"title":"Editor B"}]`, "Editor"); err == nil {
		t.Fatal("ambiguous window")
	}
	if _, err := matchControl(`{"partial":true,"controls":[{"control":"a","label":"OK","actions":["invoke"]}]}`, "OK", "invoke"); err == nil {
		t.Fatal("partial snapshot")
	}
	if _, err := matchControl(`{"controls":[{"control":"a","label":"OK","actions":["invoke"]},{"control":"b","label":"OK","actions":["invoke"]}]}`, "OK", "invoke"); err == nil {
		t.Fatal("ambiguous control")
	}
	for _, tool := range desktopTools(false) {
		if computeruse.Physical(strings.TrimPrefix(tool.Name, "computeruse_")) {
			t.Fatal("physical tool in default mode")
		}
	}
	p, err := decodeDesktopPlan(`{"window":"Editor","actions":[{"action":"key","text":"7"},{"action":"key","text":"8"}]}`, true)
	if err != nil {
		t.Fatal(err)
	}
	a := agent.New(agent.Config{})
	count := 0
	a.Execute = func(ctx context.Context, name string, v *jscompat.Value) agent.Outcome {
		if name == "computeruse_windows" {
			return agent.Outcome{Text: `[{"title":"Editor","window":"w0123456789abcdef"}]`}
		}
		count++
		return agent.Outcome{Failed: true, Text: "denied"}
	}
	if n, e := executeDesktopPlan(t.Context(), a, p, true); n != 0 || e == nil || count != 1 {
		t.Fatal("failed action retried or continued")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := executeDesktopPlan(ctx, a, p, true); e == nil || count != 1 {
		t.Fatal("cancellation ignored")
	}
}

func TestDesktopArguments(t *testing.T) {
	if _, err := computeruse.Arguments("windows", []byte(`{"window":"unused","x":42,"control":"","text":"","steps":0}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := computeruse.Arguments("windows", []byte(`{"action":"key"}`)); err == nil {
		t.Fatal("conflicting action")
	}
	if _, err := computeruse.Arguments("set", []byte(`{"window":"w0123456789abcdef","control":"c0123456789abcdef","text":"a","x":15}`)); err == nil {
		t.Fatal("conflicting write")
	}
	r, err := computeruse.Arguments("click", []byte(`{"window":"w0123456789abcdef","x":"7","y":8}`))
	if err != nil || *r.X != 7 || *r.Y != 8 {
		t.Fatal(err)
	}
}

func TestDesktopBatchBinding(t *testing.T) {
	plan, err := decodeDesktopPlan(`{"window":"Demo","actions":[{"action":"set","control":"City","text":"서울"}]}`, false)
	if err != nil {
		t.Fatal(err)
	}
	b := desktopBatch{plan: plan}
	approvals := 0
	bind := func(raw string, allow bool) error {
		selected, err := b.bind(raw, func(body string) bool {
			approvals++
			if !strings.Contains(body, "서울") || !strings.Contains(body, "Demo") {
				t.Fatal("incomplete preview")
			}
			return allow
		})
		if strings.Contains(selected, "private") {
			t.Fatal("unrelated title returned")
		}
		return err
	}
	initial := `[{"title":"Demo","identity":"a","window":"one"},{"title":"private","identity":"b","window":"two"}]`
	if bind(initial, false) == nil || b.window != "" {
		t.Fatal("denial ignored")
	}
	if bind(initial, true) != nil || bind(strings.Replace(initial, "one", "resized", 1), false) != nil || approvals != 2 || b.window != "resized" {
		t.Fatal("resize")
	}
	if bind(strings.Replace(initial, "Demo", "*Demo", 1), false) == nil || approvals != 3 {
		t.Fatal("rename")
	}
	if bind(strings.Replace(initial, `"a"`, `"c"`, 1), true) == nil || approvals != 3 {
		t.Fatal("replacement")
	}
	if bind(strings.Replace(initial, "private", "Demo 2", 1), true) == nil {
		t.Fatal("ambiguous")
	}
	value := "서울"
	r := computeruse.Request{Window: b.window, Action: "set", Text: &value}
	if !b.covers(r, "City", "edit") || b.covers(r, "City", "document") || b.covers(r, "Other", "edit") {
		t.Fatal("scope")
	}
	b.title = "결제"
	if b.covers(r, "City", "edit") {
		t.Fatal("sensitive")
	}
	b.title = "Demo"
	value = "changed"
	if b.covers(r, "City", "edit") {
		t.Fatal("value substitution")
	}
	r.Action = "invoke"
	if b.covers(r, "City", "edit") {
		t.Fatal("button")
	}
	if _, err := decodeDesktopPlan(`{"window":"Demo","actions":[{"action":"invoke","control":"OK"}]}`, true); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopUnicodeLimit(t *testing.T) {
	for _, n := range []int{4096, 4097} {
		raw := `{"window":"w0123456789abcdef","control":"c0123456789abcdef","text":"` + strings.Repeat("한", n) + `"}`
		if _, err := computeruse.Arguments("set", []byte(raw)); (err == nil) != (n == 4096) {
			t.Fatalf("%d: %v", n, err)
		}
	}
}

func TestDesktopExternalPlan(t *testing.T) {
	plan, err := compactDesktopPlan(`["메모장",["set","텍스트 편집기","01"],["invoke","닫기"]]`)
	if err != nil || plan.Window != "메모장" || len(plan.Actions) != 2 || plan.Actions[0]["text"] != "01" || plan.Actions[1]["control"] != "닫기" {
		t.Fatal(plan, err)
	}
	for _, s := range []string{
		`[]`, `["",["invoke","ok"]]`, `["x",["set","a",null]]`, `["x",["set","a",123]]`,
		`["x",["click",1,2]]`, `["x",["invoke","ok","extra"]]`, `["x",["invoke","ok"],["shell","bad"]]`,
		`["x",["invoke","ok"]] trailing`, `["x",["set","a","x"]` + strings.Repeat(`,["invoke","ok"]`, 12) + `]`,
	} {
		if _, err := compactDesktopPlan(s); err == nil {
			t.Fatal(s)
		}
	}
}

func TestDesktopDiscovery(t *testing.T) {
	raw := `{"controls":[{"control":"c1","role":"button","label":"Archive","actions":["invoke"],"value":"secret"},{"role":"edit","label":"no token","actions":["set"]}]}`
	choices, e := desktopChoices(raw)
	if e != nil || len(choices) != 1 {
		t.Fatal(choices, e)
	}
	b := desktopBinding{room: "Ledger", choices: choices}
	if strings.Contains(b.prompt("go"), "secret") || strings.Contains(b.prompt("go"), "c1") {
		t.Fatal("unexpected data")
	}
	p, e := compactDesktopPlan(`["Ledger",["invoke","Archive"]]`)
	if e != nil || b.resolve(&p) != nil {
		t.Fatal(e)
	}
	for _, s := range []string{`["Other",["invoke","Archive"]]`, `["Ledger",["set","Archive","a"]]`, `["Ledger",["invoke","Arch"]]`} {
		q, _ := compactDesktopPlan(s)
		if b.resolve(&q) == nil {
			t.Fatal(s)
		}
	}
	b.choices = append(choices, choices[0])
	if b.resolve(&p) == nil {
		t.Fatal("ambiguous")
	}
	if _, err := desktopChoices(`{"partial":true,"controls":[]}`); err == nil {
		t.Fatal("partial")
	}
	batch := desktopBatch{plan: p, expected: "w1"}
	if _, err := batch.bind(`[{"title":"Ledger","identity":"i","window":"w2"}]`, func(string) bool { return true }); err == nil {
		t.Fatal("swapped")
	}
}

func TestDesktopPointClick(t *testing.T) {
	const plan = `{"window":"Example","actions":[{"action":"pointclick","control":"Go"}]}`
	if _, err := decodeDesktopPlan(plan, false); err == nil {
		t.Fatal("background physical input")
	}
	if _, err := decodeDesktopPlan(plan, true); err != nil {
		t.Fatal(err)
	}
	const snapshot = `{"controls":[{"label":"Go"},{"label":"Go","control":"c123","actions":["invoke"]}]}`
	if id, err := matchControl(snapshot, "Go", "pointclick"); err != nil || id != "c123" {
		t.Fatal(id, err)
	}
}

func TestDesktopIntentLimits(t *testing.T) {
	p, e := decodeDesktopPlan(`{"window":"Book","actions":[{"action":"invoke","control":"Alpha"},{"action":"invoke","control":"Alpha"}]}`, false)
	if e != nil || verifyDesktopIntent("Alpha 버튼을 두 번만 눌러", p) != nil || verifyDesktopIntent("버튼 3번만 눌러", p) == nil {
		t.Fatal(e)
	}
	p.Actions[1]["control"] = "Beta"
	if verifyDesktopIntent("버튼 두 번만", p) == nil {
		t.Fatal("extra navigation")
	}
	p, e = decodeDesktopPlan(`{"window":"Book","actions":[{"action":"set","control":"Line","text":"XYZ"}]}`, false)
	if e != nil || verifyDesktopIntent("XYZ 입력", p) != nil || verifyDesktopIntent("ABC 입력", p) == nil {
		t.Fatal("literal")
	}
}

func TestDesktopUnrequestedButton(t *testing.T) {
	p, e := decodeDesktopPlan(`{"window":"Tools","actions":[{"action":"invoke","control":"Inspect"},{"action":"invoke","control":"Open"},{"action":"invoke","control":"Finish"}]}`, false)
	if e != nil || verifyDesktopIntent("Inspect에서 OPEN 다음 Finish", p) == nil {
		t.Fatal("extra button from window title")
	}
	if verifyDesktopIntent("Inspect 누른 뒤 Open 다음 Finish", p) != nil {
		t.Fatal("explicit actions")
	}
	p.Actions = p.Actions[1:]
	if verifyDesktopIntent("Open 다음 Finish", p) != nil {
		t.Fatal("two actions")
	}
}

func TestDesktopNumbered(t *testing.T) {
	b := desktopBinding{room: "Desk", choices: []desktopChoice{{"Amount", "edit", "set"}, {"Go", "button", "invoke"}}}
	p, e := b.decode(`[{"id":1,"text":"45"},{"id":2},{"id":2}]`)
	if e != nil || b.resolve(&p) != nil || p.Window != "Desk" || len(p.Actions) != 3 || p.Actions[0]["text"] != "45" || p.Actions[1]["control"] != "Go" || p.Actions[2]["action"] != "invoke" {
		t.Fatal(p, e)
	}
	if !strings.Contains(string(b.format().Bytes()), "enum") {
		t.Fatal("unconstrained IDs")
	}
	for _, raw := range []string{`[]`, `[{"id":0}]`, `[{"id":3}]`, `[{"id":1}]`, `[{"id":1,"text":null}]`, `[{"id":2,"text":"x"}]`, `[{"id":2,"window":"other"}]`, `[{"id":"1","text":"x"}]`, `[{"id":2},{"id":-1}]`, "[" + strings.Repeat(`{"id":2},`, 12) + `{"id":2}]`} {
		if _, e := b.decode(raw); e == nil {
			t.Fatal(raw)
		}
	}
	b.choices = append(b.choices, b.choices[1])
	if b.resolve(&p) == nil {
		t.Fatal("ambiguous label")
	}
}
