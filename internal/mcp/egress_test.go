package mcp

import (
	"errors"
	"testing"

	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestStrictBlocksServers(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	var seen []string
	egress.Set(true, func(kind, target string) { seen = append(seen, kind+"|"+target) })
	remote, _ := jscompat.From(map[string]any{"url": "https://mcp.example.invalid/sse", "type": "sse"})
	local, _ := jscompat.From(map[string]any{"command": "npx", "args": []any{"-y", "some-server"}})
	s := &session{}
	for _, cfg := range []*jscompat.Value{remote, local} {
		if _, err := s.transport(cfg, &tail{}); !errors.Is(err, egress.ErrBlocked) {
			t.Fatal(err)
		}
	}
	if s.process != nil || len(seen) != 2 || seen[0] != "MCP 원격 연결|mcp.example.invalid" || seen[1] != "MCP 서버 실행|npx" {
		t.Fatal(s.process != nil, seen)
	}
}
