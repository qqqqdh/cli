package check

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"

	"sync"
	"testing"
	"time"
)

func stress(t *testing.T, n int, d time.Duration) {
	ctx, cancel := context.WithTimeout(t.Context(), d)
	var wg, ready sync.WaitGroup
	ready.Add(n)
	for range n {
		wg.Go(func() {
			ready.Done()
			for ctx.Err() == nil {
				for range 100000 {
				}
			}
		})
	}
	ready.Wait()
	t.Cleanup(func() { cancel(); wg.Wait() })
}

func TestPaste(t *testing.T) {
	if *mode != "paste" && *mode != "cli" {
		t.Skip("use -replay paste or cli")
	}
	dir := t.TempDir()
	cli := *mode == "cli"
	var mu sync.Mutex
	var got []string
	if cli {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/chat" {
				http.NotFound(w, r)
				return
			}
			var req struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			content := ""
			for _, m := range req.Messages {
				if m.Role == "user" {
					content = m.Content
				}
			}
			mu.Lock()
			got = append(got, content)
			mu.Unlock()
			fmt.Fprintln(w, `{"message":{"role":"assistant","content":"QA_ACCEPTED"},"done":true}`)
		}))
		defer server.Close()
		must(t, os.Mkdir(filepath.Join(dir, ".ollacode"), 0700))
		must(t, os.WriteFile(filepath.Join(dir, ".ollacode", "config.json"), fmt.Appendf(nil, `{"ollamaHost":%q,"model":"fixture"}`, server.URL), 0600))
	}
	for _, size := range widths {
		t.Run(fmt.Sprint(size[0]), func(t *testing.T) {
			r := open(t, dir, size[0], 30, "")
			n := runtime.GOMAXPROCS(0)
			stress(t, n, 15*time.Second)
			time.Sleep(250 * time.Millisecond)
			start := time.Now()
			r.send("\x1b[200~" + long + "\x1b[201~")
			end := "끝문장▏"
			if cli {
				end = "끝문장│"
			}
			r.wait(end, 5*time.Second)
			t.Logf("%d columns · %d workers · %d chars · %d ms", size[0], n, len([]rune(long)), time.Since(start).Milliseconds())
			if cli {
				r.send("\r")
				r.wait("QA_ACCEPTED", 20*time.Second)
				mu.Lock()
				ok := len(got) == 1 && got[0] == long
				got = nil
				mu.Unlock()
				if !ok {
					t.Fatal("pasted message changed")
				}
			}
			r.quit()
		})
	}
}
