package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Exercise the native provider parser without ever starting an installed CLI.
func replay() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := config.UserHome()
	if err != nil {
		return err
	}
	client := provider.Client{Home: home}
	user, err := jscompat.Parse([]byte(`{"role":"user","content":"안녕"}`))
	if err != nil {
		return err
	}
	tool, err := jscompat.Parse([]byte(`{"function":{"name":"read_file"}}`))
	if err != nil {
		return err
	}
	req := provider.ChatRequest{Messages: []*jscompat.Value{user}, Tools: []*jscompat.Value{tool}}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var v struct{ Fixture json.RawMessage }
		if err := in.Decode(&v); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		var f struct {
			Name, Provider string
			Cancel         bool
		}
		if err := json.Unmarshal(v.Fixture, &f); err != nil {
			return err
		}
		client.Start = func(c provider.Command) (provider.Process, error) {
			c.Path = self
			c.Env = append(c.Env, "FAKE_CASE="+string(v.Fixture))
			return provider.Start(c)
		}
		timeout := 30 * time.Second
		if f.Cancel {
			timeout = 700 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		chunk, err := client.Chat(ctx, f.Provider, req)
		cancel()
		result := map[string]any{"name": f.Name, "chunks": []json.RawMessage{}}
		switch {
		case err == nil:
			result["chunks"] = []json.RawMessage{chunk.Bytes()}
		case f.Cancel && errors.Is(err, context.DeadlineExceeded):
			result["error"] = []string{"TimeoutError", "The operation was aborted due to timeout"}
		default:
			result["error"] = []string{"Error", err.Error()}
		}
		if err = out.Encode(result); err != nil {
			return err
		}
	}
}
