package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/duo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// DuoVersion makes stored tool lists stale when the tools of the duo server change.
const DuoVersion = "1.1.0"

func duoTools() []*sdk.Tool {
	pattern, _ := json.Marshal(duo.RolePattern)
	role := func(name string) string {
		return fmt.Sprintf(`{"type":"string","pattern":%s,"maxLength":200,"description":"codex, claude, antigravity, provider/model, or ollama/model:tag","default":%q}`, pattern, name)
	}
	schema := json.RawMessage(`{"type":"object","additionalProperties":false,"required":["goal"],"properties":{` +
		`"goal":{"type":"string","minLength":1,"maxLength":24000,"description":"Requested project change and constraints"},` +
		`"architect":` + role("antigravity") + `,"reviewer":` + role("codex") + `}}`)
	hints := func(destructive bool) *sdk.ToolAnnotations {
		open := true
		return &sdk.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &open}
	}
	return []*sdk.Tool{
		{Name: "duo_plan", Description: "Two participants (Ollama or cloud CLI) design and review a division of work with files and checks.",
			InputSchema: schema, Annotations: hints(false)},
		{Name: "duo_sprint", Description: "Run a two-provider coding sprint in the configured workspace: design, peer review, assigned edits and tests. Modifies real files.",
			InputSchema: schema, Annotations: hints(true)},
	}
}

// eofReader cancels the work of the server as soon as its input ends.
type eofReader struct {
	io.Reader
	ended func()
}

func (r eofReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil {
		r.ended()
	}
	return n, err
}

func (eofReader) Close() error { return nil }

type writer struct{ io.Writer }

func (writer) Close() error { return nil }

// ServeDuo is the built-in duo server on in and out. It works in root until in ends.
func ServeDuo(ctx context.Context, home config.Home, root string, in io.Reader, out io.Writer) error {
	root, err := filepath.Abs(root)
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		return err
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return errors.New("Duo 작업 폴더를 확인하세요: " + root)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	nested := os.Getenv("OLLACODE_DUO_CHILD") == "1"
	server := sdk.NewServer(&sdk.Implementation{Name: "ollacode-duo", Version: DuoVersion},
		&sdk.ServerOptions{Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}}})
	var busy atomic.Bool
	refuse := func(text string) *sdk.CallToolResult {
		return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: text}}}
	}
	call := func(ctx context.Context, r *sdk.CallToolRequest) *sdk.CallToolResult {
		if nested {
			return refuse("Duo 중첩 실행은 지원하지 않습니다.")
		}
		if !busy.CompareAndSwap(false, true) {
			return refuse("이 서버에서 Duo 작업을 진행 중입니다.")
		}
		defer busy.Store(false)
		text, err := runDuo(ctx, home, root, r)
		if err != nil {
			return refuse(err.Error())
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}
	}
	// The two requests are answered here instead of with AddTool: an unknown tool or a
	// wrong argument is a result the model can read, not a protocol error.
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(c context.Context, method string, r sdk.Request) (sdk.Result, error) {
			switch method {
			case "tools/list":
				if nested {
					return &sdk.ListToolsResult{Tools: []*sdk.Tool{}}, nil
				}
				return &sdk.ListToolsResult{Tools: duoTools()}, nil
			case "tools/call":
				if r, ok := r.(*sdk.CallToolRequest); ok {
					c, stop := context.WithCancel(c)
					defer stop()
					defer context.AfterFunc(ctx, stop)()
					return call(c, r), nil
				}
			}
			return next(c, method, r)
		}
	})
	err = server.Run(ctx, &sdk.IOTransport{Reader: eofReader{in, cancel}, Writer: writer{out}, MaxLineLength: -1})
	if ctx.Err() != nil {
		return nil // the client left
	}
	return err
}

func runDuo(ctx context.Context, home config.Home, root string, r *sdk.CallToolRequest) (string, error) {
	loaded, err := home.Load(root, false)
	if err != nil {
		return "", err
	}
	input := jscompat.NewObject()
	if len(r.Params.Arguments) > 0 {
		if input, err = jscompat.Parse(r.Params.Arguments); err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, DuoTimeout(loaded.Config))
	defer cancel()
	progress := func(stage string, finished int) error {
		token := r.Params.GetProgressToken()
		if token == nil {
			return nil
		}
		p := &sdk.ProgressNotificationParams{ProgressToken: token, Progress: float64(finished), Message: stage}
		if r.Params.Name == "duo_plan" {
			p.Total = 2
		}
		return r.Session.NotifyProgress(ctx, p)
	}
	budget, _ := loaded.Config.Get("taskTokenBudget").Num()
	client := &provider.Client{Home: home, Start: provider.Start}
	var text string
	_, err = home.Track(ctx, root, "mcp "+r.Params.Name, int64(budget), func(s string) { fmt.Fprintln(os.Stderr, s) },
		func(ctx context.Context) (err error) {
			text, err = duo.Run(ctx, r.Params.Name, input, duo.Options{Dir: root, Config: loaded.Config, Run: duo.Participants(client, loaded.Config), Progress: progress})
			return err
		})
	return text, err
}

// DuoTimeout covers the five stages of a sprint and a minute for the rest. It is also
// Options.DuoTimeout of the client.
func DuoTimeout(cfg *jscompat.Value) time.Duration {
	return 5*duo.StageTimeout(cfg) + time.Minute
}

// ResolveBuiltins fills in how the servers marked "builtin" are started: this program
// serves them itself. Load leaves the marker so that settings stay free of paths.
func ResolveBuiltins(servers *jscompat.Value, program, cwd string) error {
	for _, name := range servers.Keys() {
		s := servers.Get(name)
		kind := s.Get("builtin").Text()
		if kind != "duo" && kind != "code-nav" {
			continue
		}
		command := map[string]string{"duo": "duo-mcp", "code-nav": "code-nav"}[kind]
		if err := errors.Join(s.Set("command", program), s.Set("args", []string{command, "--root", cwd})); err != nil {
			return err
		}
	}
	return nil
}
