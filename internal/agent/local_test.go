package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/tools"
)

// Explicit opt-in only. The model cannot choose an executable, path or payload.
// Use a temporary home and project, and exercise each fixed operation once.
func TestLocalLlama(t *testing.T) {
	if os.Getenv("OLLACODE_TEST_LLAMA") != "1" {
		t.Skip("requires local llama3.1:8b")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	client := ollama.New("http://127.0.0.1:11434")
	opts := val(`{"temperature":0,"num_ctx":4096,"num_predict":160}`)
	for _, tc := range []struct{ name, raw, expect string }{
		{"read_file", `{"path":"note.txt"}`, "ORANGE"},
		{"edit_file", `{"path":"note.txt","old_string":"ORANGE","new_string":"BLUE"}`, "Edited"},
		{"run_shell", `{"command":"echo OLLACODE_TEST_OK"}`, "OLLACODE_TEST_OK"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "note.txt")
			if err := os.WriteFile(path, []byte("ORANGE"), 0600); err != nil {
				t.Fatal(err)
			}
			args := val(tc.raw)
			props := jscompat.NewObject()
			for _, k := range args.Keys() {
				_ = props.Set(k, val(`{"type":"string"}`))
			}
			schema := val(`{"type":"object"}`)
			_ = schema.Set("properties", props)
			_ = schema.Set("required", args.Keys())
			a := New(Config{Dir: dir, Model: "llama3.1:8b", NumCtx: 4096, Threshold: 2000, MaxTurns: 4, Options: opts, Ollama: client,
				System: "Use the requested native function once. After its result reply OK in plain text.",
				Tools:  []Tool{{Name: tc.name, Description: "Perform the requested operation.", Parameters: schema}}})
			executed := false
			a.Execute = func(ctx context.Context, name string, got *jscompat.Value) Outcome {
				var x, y any
				if err := json.Unmarshal(got.Bytes(), &x); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(args.Bytes(), &y); err != nil {
					t.Fatal(err)
				}
				if executed || name != tc.name || !reflect.DeepEqual(x, y) {
					return Outcome{Failed: true, Text: "ERROR: use the exact requested arguments only once."}
				}
				req, known := tools.Describe(tc.name)
				if !known || permission.Decide(req, config.Policy{}, true).Kind != permission.Allow {
					t.Fatal("unexpected tool")
				}
				plan, err := tools.Prepare(tc.name, dir, args.Bytes(), false)
				if err != nil {
					t.Fatal(err)
				}
				out, err := plan.Run(ctx)
				if err != nil || out.Failed || !strings.Contains(out.Text, tc.expect) {
					t.Fatal("operation failed", err)
				}
				executed = true
				return Outcome{Text: tc.expect}
			}
			stop, err := a.Run(ctx, "Call "+tc.name+" with exactly these arguments: "+tc.raw, "")
			if err != nil || !executed || stop != "" {
				t.Fatalf("executed=%v stop=%s err=%v", executed, stop, err)
			}
			data, err := os.ReadFile(path)
			want := "ORANGE"
			if tc.name == "edit_file" {
				want = "BLUE"
			}
			if err != nil || string(data) != want {
				t.Fatal("unexpected file result", err)
			}
		})
	}
}

func TestLocalVision(t *testing.T) {
	if os.Getenv("OLLACODE_TEST_VISION") != "1" {
		t.Skip("requires local qwen3-vl:4b-instruct and llama3.1:8b")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	a := New(Config{Dir: t.TempDir(), Model: "llama3.1:8b", NumCtx: 4096, Threshold: 2000, MaxTurns: 2, Ollama: ollama.New("http://127.0.0.1:11434"), Options: val(`{"temperature":0,"num_ctx":4096,"num_predict":100}`)})
	stop, err := a.RunInput(ctx, Input{Text: "What is the solid color of this square? Reply with one English color word.", VisionModel: "qwen3-vl:4b-instruct", Images: []Image{{"square.png", base64.StdEncoding.EncodeToString(b.Bytes())}}})
	if err != nil || stop != "" {
		t.Fatal(stop, err)
	}
	user := a.Messages[1].Get("content").Text()
	if !strings.Contains(user, "<attached_images") || !strings.Contains(strings.ToLower(user), "red") || !strings.Contains(strings.ToLower(a.Messages[2].Get("content").Text()), "red") {
		t.Fatal("expected red in description and answer")
	}
}
