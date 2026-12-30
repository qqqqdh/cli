// Package ollama is a small client for the Ollama HTTP API.
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net"
	"net/http"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Error is a failure the user can act on. Status is 0 when no answer arrived.
type Error struct {
	Message string
	Status  int
	Body    string // the server's own message
	Err     error
}

func (e *Error) Error() string { return e.Message }
func (e *Error) Unwrap() error { return e.Err }

var noTools, noThinking = regexp.MustCompile(`(?i)does not support tools`), regexp.MustCompile(`(?i)does not support thinking`)

func bodyMatches(err error, re *regexp.Regexp) bool {
	var e *Error
	return errors.As(err, &e) && re.MatchString(e.Body)
}

// LacksTools and LacksThinking tell the caller to repeat the request without the feature.
func LacksTools(err error) bool    { return bodyMatches(err, noTools) }
func LacksThinking(err error) bool { return bodyMatches(err, noThinking) }

// Ollama answers only after it has read the whole prompt, which can take many minutes on
// a slow CPU, so only connecting has a time limit. Like 2.0.22 it ignores proxy settings.
var transport = &http.Transport{
	DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout: 10 * time.Second,
	IdleConnTimeout:     90 * time.Second,
}

type Client struct {
	host string
	http *http.Client
}

// New expects a host such as config's ollamaHost: http://127.0.0.1:11434.
func New(host string) *Client { return &Client{host, &http.Client{Transport: transport}} }

// Request is the body of /api/chat. Empty optional fields are left out.
type Request struct {
	Model     string
	Messages  []*jscompat.Value
	Tools     []*jscompat.Value
	Options   *jscompat.Value
	Think     *jscompat.Value // true, false, a level, or nil to leave the choice to the model
	KeepAlive *jscompat.Value // "30m" or seconds
	Format    *jscompat.Value // JSON schema of the answer
	Whole     bool            // one chunk with the complete answer
}

func (r Request) body() []byte {
	b := jscompat.NewObject()
	_ = b.Set("model", r.Model)
	_ = b.Set("messages", jscompat.NewArray(r.Messages...))
	_ = b.Set("stream", !r.Whole)
	if r.Options != nil {
		_ = b.Set("options", r.Options)
	}
	if len(r.Tools) > 0 {
		_ = b.Set("tools", jscompat.NewArray(r.Tools...))
	}
	if r.Think != nil {
		_ = b.Set("think", r.Think)
	}
	if r.Format != nil {
		_ = b.Set("format", r.Format)
	}
	if r.KeepAlive.Truthy() {
		_ = b.Set("keep_alive", r.KeepAlive)
	}
	return b.Bytes()
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	// /private strict: only this computer's Ollama and only local models.
	if egress.Strict() {
		if !egress.Loopback(c.host) {
			return nil, egress.Check("원격 Ollama", "Ollama 주소")
		}
		var sent struct {
			Model string `json:"model"`
			Name  string `json:"name"`
		}
		_ = json.Unmarshal(body, &sent)
		for _, m := range []string{sent.Model, sent.Name} {
			if egress.CloudModel(m) {
				return nil, egress.Check("클라우드 모델", m)
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.host+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

const (
	maxLine  = 64 << 20
	maxError = 1 << 20
)

var errUnfinished = &Error{Message: "네트워크 응답이 완료 전에 끝났습니다. /retry 로 다시 시도하세요."}

// errIncomplete is for a whole answer, which is not part of the chat that /retry repeats.
var errIncomplete = &Error{Message: "Ollama 응답이 완료 전에 끝났습니다."}

// Chat streams the parts of an answer. The last pair carries the error, if any; a
// cancelled ctx is reported as ctx.Err(). A stream that ends without "done" is an error.
// Usage goes to the meter of the surrounding config.Home.Track.
func (c *Client) Chat(ctx context.Context, r Request) iter.Seq2[*jscompat.Value, error] {
	return func(yield func(*jscompat.Value, error) bool) {
		if err := c.chat(ctx, r, func(v *jscompat.Value) bool { return yield(v, nil) }); err != nil {
			yield(nil, err)
		}
	}
}

func (c *Client) chat(ctx context.Context, r Request, yield func(*jscompat.Value) bool) error {
	body, meter := r.body(), config.MeterFrom(ctx)
	release, err := meter.Reserve(string(body))
	if err != nil {
		return err
	}
	defer release()
	res, err := c.do(ctx, http.MethodPost, "/api/chat", body)
	if ctx.Err() != nil {
		if err == nil {
			res.Body.Close()
		}
		return ctx.Err()
	}
	if err != nil {
		return &Error{Message: fmt.Sprintf("Ollama(%s)에 연결할 수 없습니다. 'ollama serve'가 실행 중인지 확인하세요. (%s)", c.host, reason(err)), Err: err}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(res.Body, maxError))
		msg := string(text)
		if v, err := jscompat.Parse(text); err == nil && v.Get("error").Kind() != jscompat.Null {
			msg = plain(v.Get("error"))
		}
		return &Error{Message: fmt.Sprintf("Ollama %d: %s", res.StatusCode, msg), Status: res.StatusCode, Body: msg}
	}
	lines, completed := bufio.NewReaderSize(res.Body, 32<<10), false
	next, unfinished := readLine, errUnfinished
	if r.Whole {
		next, unfinished = readAll, errIncomplete
	}
	for {
		line, err := next(lines)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil && err != io.EOF {
			if errors.Is(err, errLongLine) {
				return err
			}
			return &Error{Message: unfinished.Message, Err: err}
		}
		if text := jscompat.Trim(string(line)); text != "" {
			v, perr := jscompat.Parse([]byte(text))
			if perr != nil {
				if err == io.EOF && !r.Whole { // cut off in the middle of a line
					return &Error{Message: unfinished.Message, Err: perr}
				}
				return &Error{Message: "Ollama 응답을 해석하지 못했습니다: " + perr.Error(), Err: perr}
			}
			v = v.Normalize()
			if e := v.Get("error"); e.Truthy() {
				return &Error{Message: "Ollama: " + plain(e), Status: 500, Body: plain(e)}
			}
			if v.Get("done").Truthy() {
				completed = true
				release()
				meter.Add(config.Call{Provider: "ollama", Model: r.Model, Input: count(v, "prompt_eval_count"), Output: count(v, "eval_count")})
			}
			if !yield(v) {
				return nil
			}
		}
		if err == io.EOF {
			break
		}
	}
	if !completed {
		return unfinished
	}
	return nil
}

var errLongLine = &Error{Message: "Ollama 응답 한 줄이 64 MiB를 넘습니다."}

// readAll returns the rest as one part, however many lines it has.
func readAll(r *bufio.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxLine+1))
	if len(data) > maxLine {
		return nil, errLongLine
	}
	if err == nil {
		err = io.EOF
	}
	return data, err
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return nil, errLongLine
		}
		line = append(line, part...)
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}

func count(v *jscompat.Value, key string) *float64 {
	if n, ok := v.Get(key).Num(); ok {
		return &n
	}
	return nil
}

func plain(v *jscompat.Value) string {
	if v.Kind() == jscompat.String {
		return v.Text()
	}
	return string(v.Bytes())
}

// reason prefers the short codes Node shows.
func reason(err error) string {
	var dns *net.DNSError
	var timeout net.Error
	const wsaRefused = syscall.Errno(10061)
	switch {
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaRefused):
		return "ECONNREFUSED"
	case errors.As(err, &dns) && dns.IsNotFound:
		return "ENOTFOUND"
	case errors.As(err, &timeout) && timeout.Timeout():
		return "ETIMEDOUT"
	}
	return strings.TrimSpace(err.Error())
}

// Reply is a whole answer.
type Reply struct {
	Text          string
	Done          bool
	Input, Output int
}

// Complete collects the text of a short answer, for example a summary.
func (c *Client) Complete(ctx context.Context, r Request) (Reply, error) {
	var out Reply
	var text strings.Builder
	for v, err := range c.Chat(ctx, r) {
		if err != nil {
			return Reply{}, err
		}
		text.WriteString(v.Get("message").Get("content").Text())
		if v.Get("done").Truthy() {
			out.Done = true
			in, _ := v.Get("prompt_eval_count").Num()
			n, _ := v.Get("eval_count").Num()
			out.Input, out.Output = out.Input+int(in), out.Output+int(n)
		}
	}
	out.Text = text.String()
	return out, nil
}

func (c *Client) json(ctx context.Context, method, path string, body []byte) (*jscompat.Value, error) {
	res, err := c.do(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, &Error{Message: fmt.Sprintf("Ollama %d", res.StatusCode), Status: res.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxLine))
	if err != nil {
		return nil, err
	}
	return jscompat.Parse(data)
}

// Models lists the installed models as the server describes them.
func (c *Client) Models(ctx context.Context) ([]*jscompat.Value, error) {
	v, err := c.json(ctx, http.MethodGet, "/api/tags", nil)
	return v.Get("models").Items(), err
}

// Capabilities returns names such as "tools" and "thinking". ok is false when unknown.
func (c *Client) Capabilities(ctx context.Context, model string) (list []string, ok bool) {
	body := jscompat.NewObject()
	_ = body.Set("model", model)
	v, err := c.json(ctx, http.MethodPost, "/api/show", body.Bytes())
	if err != nil || v.Get("capabilities").Kind() != jscompat.Array {
		return nil, false
	}
	for _, x := range v.Get("capabilities").Items() {
		list = append(list, x.Text())
	}
	return list, true
}
