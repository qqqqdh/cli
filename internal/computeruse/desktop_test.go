package computeruse

import (
	"context"
	"errors"
	"testing"
)

func TestRequests(t *testing.T) {
	w := "w0123456789abcdef"
	for _, args := range []string{
		`{"action":"windows"}`, `{"action":"click","window":"` + w + `","x":0,"y":4}`,
		`{"action":"set","window":"` + w + `","control":"c0123456789abcdef","text":"한글"}`,
		`{"action":"key","window":"` + w + `","text":"ctrl+shift+a"}`,
		`{"action":"scroll","window":"` + w + `","x":1,"y":2,"steps":-2}`,
		`{"action":"drag","window":"` + w + `","x":1,"y":2,"to_x":3,"to_y":4}`,
	} {
		if _, err := Parse([]byte(args)); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range []string{
		`{}`, `{"action":"windows","text":"x"}`, `{"action":"unknown"}`, `{"action":"invoke"}`,
		`{"action":"set","window":"` + w + `","control":"c0123456789abcdef","text":null}`,
		`{"action":"drag","window":"` + w + `","x":1,"y":1}`,
		`{"action":"click","window":"` + w + `","x":-1,"y":1}`,
		`{"action":"key","window":"` + w + `","text":"win+r"}`,
		`{"action":"scroll","window":"` + w + `","x":0,"y":0,"steps":11}`,
	} {
		if _, err := Parse([]byte(args)); err == nil {
			t.Fatal(args)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Run(ctx, Request{Action: "windows"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
