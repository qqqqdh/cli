package provider

import (
	"errors"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/egress"
)

func TestStrictBlocksRun(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	started := false
	c := &Client{Home: config.Home(t.TempDir()), Start: func(Command) (Process, error) {
		started = true
		return nil, errors.New("not reached")
	}}
	var seen []string
	egress.Set(true, func(kind, target string) { seen = append(seen, kind+"|"+target) })
	for _, p := range []string{"codex", "claude", "antigravity"} {
		if _, err := c.Run(t.Context(), p, Request{Prompt: "secret prompt"}); !errors.Is(err, egress.ErrBlocked) {
			t.Fatal(p, err)
		}
	}
	if started || len(seen) != 3 || seen[0] != "외부 CLI 요청|codex" {
		t.Fatal(started, seen)
	}
	egress.Set(false, nil)
	if err := c.permit("codex", Model); err != nil {
		t.Fatal("still blocked after off", err)
	}
}
