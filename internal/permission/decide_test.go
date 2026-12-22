package permission

import (
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
)

func TestDecideTable(t *testing.T) {
	type tool struct {
		r     Request
		group string // what the call is governed by
	}
	tools := []tool{
		{Request{Tool: "read_file", ReadOnly: true}, "read"}, {Request{Tool: "list_dir", ReadOnly: true}, "read"},
		{Request{Tool: "glob", ReadOnly: true}, "read"}, {Request{Tool: "grep", ReadOnly: true}, "read"},
		{Request{Tool: "write_file", Edits: true}, "write"}, {Request{Tool: "edit_file", Edits: true}, "write"},
		{Request{Tool: "run_shell"}, "shell"}, {Request{Tool: "load_skill", ReadOnly: true}, "read"},
		{Request{Tool: "mcp__s__t", MCP: true}, "mcp"}, {Request{Tool: "mcp__s__t", MCP: true, ReadOnly: true}, "mcp"},
		{Request{Tool: "mcp_call_tool", ReadOnly: true}, "mcp"}, {Request{Tool: "mcp_search_tools", ReadOnly: true}, "mcp"},
	}
	// Without a policy and outside restricted mode.
	plain := map[string]map[string]Kind{
		"ask":         {"read": Allow, "write": Ask, "shell": Ask, "mcp": Ask},
		"acceptEdits": {"read": Allow, "write": Allow, "shell": Ask, "mcp": Ask},
		"auto":        {"read": Allow, "write": Allow, "shell": Allow, "mcp": Allow},
		"unknown":     {"read": Allow, "write": Ask, "shell": Ask, "mcp": Ask},
	}
	inRestricted := map[string]bool{"read_file": true, "list_dir": true, "write_file": true, "edit_file": true}
	n := 0
	for _, tl := range tools {
		for mode, row := range plain {
			for _, denied := range []string{"", "read", "write", "shell", "mcp"} {
				for _, limited := range []bool{false, true} {
					for _, approved := range []bool{false, true} {
						want := row[tl.group]
						if tl.r.Tool == "mcp_search_tools" { // Ollacode's own read-only list
							want = Allow
						}
						if approved {
							want = Allow
						}
						if denied == tl.group || limited && !inRestricted[tl.r.Tool] {
							want = Deny
						}
						r := tl.r
						r.Provider, r.Mode, r.Restricted = "ollama", mode, limited
						p := config.Policy{}
						if denied != "" {
							p.Rules = map[string]bool{denied: false}
						}
						got := Decide(r, p, approved)
						if got.Kind != want || (got.Reason != "") != (want == Deny) {
							t.Errorf("%+v 거부 %q 승인 %v: %+v, 기대 %s", r, denied, approved, got, want)
						}
						n++
					}
				}
			}
		}
	}
	t.Logf("%d개 조합", n)
}
