package agent

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qqqqdh/ollacode/internal/ollama"
)

func TestDescribeScreen(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			fmt.Fprint(w, `{"capabilities":["vision"]}`)
		case "/api/chat":
			b, _ := io.ReadAll(r.Body)
			msgs := val(string(b)).Get("messages").Items()
			if len(msgs) != 1 || msgs[0].Get("images").Items()[0].Text() != "YWJj" {
				t.Error("unexpected screenshot request")
			}
			fmt.Fprint(w, `{"message":{"content":"button"},"done":true}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer server.Close()
	a := fixture(t)
	a.Ollama = ollama.New(server.URL)
	before := len(a.Messages)
	s, err := a.DescribeScreen(t.Context(), "YWJj", "300x250")
	if err != nil || s != "button" || len(a.Messages) != before {
		t.Fatal(s, err, len(a.Messages))
	}
}
