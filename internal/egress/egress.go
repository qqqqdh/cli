// Package egress is the process-wide switch behind /private strict.
// Network and process paths call Check right before data could leave the
// machine. It is off unless the interactive CLI turns it on.
package egress

import (
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
)

var ErrBlocked = errors.New("/private strict · 외부 전송이 차단돼 실행하지 않았습니다 · /private status")

var (
	strict atomic.Bool
	hook   atomic.Pointer[func(kind, target string)]
)

// Set turns strict mode on or off. onBlock receives the kind and target of each
// refused request, never its content. It may be nil.
func Set(on bool, onBlock func(kind, target string)) {
	if onBlock != nil {
		hook.Store(&onBlock)
	} else {
		hook.Store(nil)
	}
	strict.Store(on)
}

func Strict() bool { return strict.Load() }

// Check returns ErrBlocked in strict mode and records the attempt.
func Check(kind, target string) error {
	if !strict.Load() {
		return nil
	}
	if f := hook.Load(); f != nil {
		(*f)(kind, target)
	}
	return ErrBlocked
}

// Loopback reports whether an Ollama host stays on this computer.
// An empty host means the default http://127.0.0.1:11434.
func Loopback(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return true
	}
	if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// CloudModel reports an Ollama model that runs on a remote service.
func CloudModel(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasSuffix(lower, ":cloud") || strings.HasSuffix(lower, "-cloud")
}
