package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

// Image is an already authorized attachment. Name is a display basename.
type Image struct{ Name, Base64 string }
type Input struct {
	Text, Web, VisionModel string
	Images                 []Image
}

func (a *Agent) EstimatedTokens() int {
	return convo.EstimatedTokens(convo.ContextMessages(a.Messages, a.Checkpoint), a.definitions)
}

func (a *Agent) WebLimit() int {
	used := a.EstimatedTokens()
	return min(3000, max(0, (a.Conversation.NumCtx-used-1000)*3/5))
}

func (a *Agent) vision(ctx context.Context, configured string) (string, bool) {
	supports := func(model string) bool {
		caps, _ := a.Ollama.Capabilities(ctx, model)
		return slices.Contains(caps, "vision")
	}
	if supports(a.Model) {
		return a.Model, true
	}
	if configured != "" {
		return configured, false
	}
	if ctx.Err() != nil {
		return "", false
	}
	models, _ := a.Ollama.Models(ctx)
	for _, m := range models {
		if ctx.Err() != nil {
			break
		}
		name := m.Get("name").Text()
		if name != "" && name != a.Model && supports(name) {
			return name, false
		}
	}
	return "", false
}

func (a *Agent) describe(ctx context.Context, model, text string, images []string) (string, error) {
	if model == "" {
		return "", errors.New("이미지를 읽을 수 있는 비전 모델이 설치되어 있지 않습니다. 예: ollama pull qwen2.5vl:7b")
	}
	what := "this image"
	if len(images) > 1 {
		what = "these images"
	}
	prompt := fmt.Sprintf(`The user attached %s with the message: "%s". Describe what is relevant in detail and transcribe all visible text exactly.`, what, jscompat.Cut(text, 500))
	m := message("user", prompt)
	_ = m.Set("images", images)
	opts := jscompat.NewObject()
	_ = opts.Set("temperature", 0.1)
	_ = opts.Set("num_ctx", max(a.Conversation.NumCtx, 8192))
	r, err := a.Ollama.Complete(ctx, ollama.Request{Model: model, Messages: []convo.Message{m}, KeepAlive: a.KeepAlive, Options: opts, Whole: true})
	return r.Text, err
}

func (a *Agent) RunInput(ctx context.Context, in Input) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.Chat == nil || a.MaxTurns < 1 || a.Conversation.NumCtx < 1 || a.Conversation.Threshold < 1 {
		return "", errors.New("에이전트 설정 오류")
	}
	if len(in.Images) == 0 {
		return a.runMessage(ctx, message("user", in.Text), in.Web)
	}
	if a.Ollama == nil {
		return "", errors.New("이미지 첨부에는 Ollama가 필요합니다.")
	}
	names, images := make([]string, len(in.Images)), make([]string, len(in.Images))
	for i, img := range in.Images {
		names[i] = img.Name
		images[i] = img.Base64
	}
	files := strings.Join(names, ", ")
	model, direct := a.vision(ctx, in.VisionModel)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var user *jscompat.Value
	if direct {
		user = message("user", in.Text+"\n\n[첨부 이미지: "+files+"]")
		_ = user.Set("images", images)
	} else {
		a.Emit("busy", fmt.Sprintf("이미지 %d개 읽는 중", len(images)))
		desc, err := a.describe(ctx, model, in.Text, images)
		a.Emit("idle", "")
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			a.Emit("warning", "⚠ "+err.Error())
			user = message("user", fmt.Sprintf("%s\n\n[The user attached images (%s) but they could not be read: %s]", in.Text, files, err))
		} else {
			user = message("user", fmt.Sprintf("%s\n\n<attached_images files=\"%s\" described_by=\"%s\">\n%s\n</attached_images>", in.Text, files, model, desc))
		}
	}
	return a.runMessage(ctx, user, in.Web)
}
