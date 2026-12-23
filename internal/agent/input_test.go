package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/ollama"
)

func TestImages(t *testing.T) {
	for _, mode := range []string{"direct", "auto", "configured", "missing", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			requests := make(chan string, 12)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				switch r.URL.Path {
				case "/api/show":
					model := val(string(b)).Get("model").Text()
					requests <- "show " + model
					if mode == "cancel" {
						cancel()
						return
					}
					if mode == "direct" || model == "eyes" && mode != "missing" {
						fmt.Fprint(w, `{"capabilities":["vision"]}`)
					} else {
						fmt.Fprint(w, `{"capabilities":["completion"]}`)
					}
				case "/api/tags":
					requests <- "tags"
					fmt.Fprint(w, `{"models":[{"name":"fixture"},{"name":"eyes"}]}`)
				case "/api/chat":
					v := val(string(b))
					model := v.Get("model").Text()
					requests <- "chat " + model
					msgs := v.Get("messages").Items()
					m := msgs[len(msgs)-1]
					content := m.Get("content").Text()
					images := m.Get("images").Items()
					if model == "eyes" || mode == "direct" {
						if len(images) != 2 || images[0].Text() != "YWJj" || images[1].Text() != "ZA==" {
							t.Error("images missing or reordered")
						}
					} else if len(images) != 0 {
						t.Error("raw images sent to text model")
					}
					if model == "eyes" {
						n, _ := v.Get("options").Get("num_ctx").Num()
						if v.Get("stream").Truthy() || n < 8192 || !strings.Contains(content, "these images") {
							t.Error("invalid vision request")
						}
						fmt.Fprint(w, `{"message":{"content":"description"},"done":true}`)
						return
					}
					if !strings.HasPrefix(content, "excerpt\n\n사용자 요청\nask") {
						t.Error("web context missing")
					}
					fmt.Fprintln(w, final)
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer server.Close()
			a := fixture(t)
			a.Ollama = ollama.New(server.URL)
			a.Chat = a.Ollama.Chat
			in := Input{Text: "ask", Web: "excerpt", Images: []Image{{"a.png", "YWJj"}, {"b.jpg", "ZA=="}}}
			if mode == "configured" {
				in.VisionModel = "eyes"
			}
			_, err := a.RunInput(ctx, in)
			if mode == "cancel" {
				if err != context.Canceled || len(a.Messages) != 1 || len(requests) != 1 {
					t.Fatal(err, len(a.Messages), len(requests))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var seen []string
			for len(requests) > 0 {
				seen = append(seen, <-requests)
			}
			expect := map[string]string{"direct": "show fixture,chat fixture", "auto": "show fixture,tags,show eyes,chat eyes,chat fixture", "configured": "show fixture,chat eyes,chat fixture", "missing": "show fixture,tags,show eyes,chat fixture"}
			if strings.Join(seen, ",") != expect[mode] {
				t.Fatal(seen)
			}
			stored := a.Messages[1].Get("content").Text()
			if strings.Contains(stored, "excerpt") {
				t.Fatal("transient excerpt saved")
			}
			switch mode {
			case "direct":
				if stored != "ask\n\n[첨부 이미지: a.png, b.jpg]" || len(a.Messages[1].Get("images").Items()) != 2 {
					t.Fatal(stored)
				}
			case "missing":
				if !strings.Contains(stored, "비전 모델") {
					t.Fatal(stored)
				}
			default:
				if !strings.Contains(stored, `<attached_images files="a.png, b.jpg" described_by="eyes">`) || !strings.Contains(stored, "description") {
					t.Fatal(stored)
				}
			}
		})
	}
}
