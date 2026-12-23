package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

type scenario struct {
	Name    string            `json:"name"`
	Limit   int               `json:"limit"`
	Replies []json.RawMessage `json:"replies"`
}

func cases() []scenario {
	call := func(name, args string) string { return `{"function":{"name":"` + name + `","arguments":` + args + `}}` }
	batch := func(calls ...string) string { return `{"tool_calls":[` + strings.Join(calls, ",") + `]}` }
	read := func(path string) string { return call("read_file", `{"path":"`+path+`"}`) }
	write := call("write_file", `{"path":"answer","content":"ok"}`)
	text := `{"content":"done"}`
	prose := `{"content":"{\"name\":\"write_file\"}"}`
	bad := batch(call("mcp_call_tool", "{}"))
	search := batch(call("mcp_search_tools", `{"query":"lookup"}`))
	mixed := batch(read("a"), write)
	var out []scenario
	add := func(name string, limit int, replies ...string) {
		c := scenario{Name: name, Limit: limit}
		for _, r := range replies {
			c.Replies = append(c.Replies, json.RawMessage(r))
		}
		out = append(out, c)
	}
	add("normal", 2, batch(read("a")), text)
	add("malformed", 3, batch("{}", call("write_file", `"{bad"`)), batch(call("read_file", `"{\"path\":\"a\",\"offset\":\"1\"}"`)), text)
	add("missing content", 2, batch(call("write_file", `{"path":"a"}`)), text)
	add("invalid", 10, bad, batch(call("mcp_search_tools", "{}")), bad)
	add("same failure", 10, batch(read("bad")), batch(call("read_file", `{"path":"./bad","offset":5}`)))
	add("new failure", 10, batch(read("bad1")), batch(read("bad2")), batch(read("bad3")), batch(read("bad4")), batch(read("bad5")), batch(read("bad6")))
	add("recover", 7, batch(read("bad")), batch(read("bad")), batch(read("bad2")), batch(read("bad"), read("a")), bad, bad, text)
	add("duplicate discovery", 9, search, bad, search, bad)
	add("duplicate read", 10, batch(read("a")))
	add("restricted reminder", 5, mixed, prose, batch(write), text)
	add("prose stalled", 5, mixed, prose)
	add("limit", 2, batch(read("a")))
	return out
}

func TestOriginalAgent(t *testing.T) {
	root := os.Getenv("OLLACODE_TARGET")
	if root == "" {
		root = "../.."
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := filepath.Abs("testdata/rounds.mjs")
	if err != nil {
		t.Fatal(err)
	}
	tools := []Tool{
		{Name: "read_file", Kind: "builtin", Parameters: val(`{"required":["path"],"properties":{"path":{"type":"string"},"offset":{"type":"integer"}}}`)},
		{Name: "write_file", Kind: "builtin", Edits: true, Parameters: val(`{"required":["path","content"],"properties":{"content":{"type":"string"}}}`)},
		{Name: "mcp_call_tool", Kind: "router"}, {Name: "mcp_search_tools", Kind: "router"},
	}
	scenarios := cases()
	data, err := json.Marshal(map[string]any{"cases": scenarios, "tools": tools})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "node", worker, root)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir, "USERPROFILE=" + cmd.Dir, "SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + os.Getenv("PATH")}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var want []any
	if err = json.Unmarshal(out, &want); err != nil || len(want) != len(scenarios) {
		t.Fatal(err, string(out))
	}
	for i, c := range scenarios {
		t.Run(c.Name, func(t *testing.T) {
			a := New(Config{Dir: cmd.Dir, System: "system", MaxTurns: c.Limit, NumCtx: 16384, Threshold: 12000, Model: "fixture", Restricted: true, Tools: tools})
			seen := []json.RawMessage{}
			calls := []string{}
			a.Chat = func(_ context.Context, r ollama.Request) iter.Seq2[*jscompat.Value, error] {
				reply := c.Replies[min(len(seen), len(c.Replies)-1)]
				seen = append(seen, jscompat.NewArray(r.Messages...).Bytes())
				return stream(`{"done":true,"message":` + string(reply) + "}")
			}
			a.Execute = func(_ context.Context, name string, args *jscompat.Value) Outcome {
				calls = append(calls, name)
				return Outcome{Text: "result", Failed: strings.HasPrefix(args.Get("path").Text(), "bad")}
			}
			stop, err := a.Run(t.Context(), "ask", "")
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(map[string]any{"seen": seen, "calls": calls, "messages": a.Messages, "stopped": stop})
			if err != nil {
				t.Fatal(err)
			}
			var got any
			if err = json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want[i]) {
				expected, _ := json.Marshal(want[i])
				actual, _ := json.Marshal(got)
				j := 0
				for j < min(len(expected), len(actual)) && expected[j] == actual[j] {
					j++
				}
				t.Fatalf("first difference at %d: JS %.250s Go %.250s", j, expected[j:], actual[j:])
			}
		})
	}
}
