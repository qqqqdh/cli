package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestTeamLocalCommand(t *testing.T) {
	m := nativeChat(t)
	for _, action := range []string{"start", "auto"} {
		if _, err := m.teamCommand(t.Context(), action, "--models ollama/ A | B | C"); err == nil || !strings.Contains(err.Error(), "--models") {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", string(m.media.home))
	t.Setenv("USERPROFILE", string(m.media.home))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = m.media.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	_ = m.ext.cfg.Set("ollamaHost", "http://127.0.0.1:11434")
	var confirmed bool
	m.send = func(msg tea.Msg) {
		if a, ok := msg.(nativeApproval); ok {
			confirmed = true
			if strings.Count(a.title, "ollama/test:1") != 3 || strings.Contains(a.body, "--models") || !strings.Contains(a.body, "first task") {
				t.Error(a.title, a.body)
			}
			a.answer <- reject
		}
	}
	if _, err := m.teamCommand(t.Context(), "start", "--models ollama/test:1 first task | second | third"); !errors.Is(err, context.Canceled) || !confirmed || len(m.ext.runs) != 0 {
		t.Fatal(err)
	}
}
