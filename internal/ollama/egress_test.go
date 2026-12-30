package ollama

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/qqqqdh/ollacode/internal/egress"
)

func TestStrictKeepsOllamaLocal(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/api/tags" {
			fmt.Fprint(w, `{"models":[]}`)
			return
		}
		fmt.Fprintln(w, `{"done":true,"message":{"role":"assistant","content":"ok"}}`)
	}))
	defer srv.Close()
	egress.Set(true, nil)
	local := New(srv.URL) // httptest listens on 127.0.0.1
	if _, err := local.Models(t.Context()); err != nil {
		t.Fatal("local Ollama blocked", err)
	}
	if _, err := local.Complete(t.Context(), Request{Model: "llama3.1:8b", Whole: true}); err != nil {
		t.Fatal("local model blocked", err)
	}
	before := hits.Load()
	if _, err := local.Complete(t.Context(), Request{Model: "gpt-oss:120b-cloud", Whole: true}); !errors.Is(err, egress.ErrBlocked) {
		t.Fatal("cloud model sent", err)
	}
	if hits.Load() != before {
		t.Fatal("cloud request reached the server")
	}
	// A remote host is refused before any connection is attempted.
	if _, err := New("http://10.255.255.1:11434").Models(t.Context()); !errors.Is(err, egress.ErrBlocked) {
		t.Fatal("remote host contacted", err)
	}
	egress.Set(false, nil)
	if _, err := local.Complete(t.Context(), Request{Model: "gpt-oss:120b-cloud", Whole: true}); errors.Is(err, egress.ErrBlocked) {
		t.Fatal("blocked after off")
	}
}
