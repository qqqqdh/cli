package update

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const assetURL = "https://github.com/qqqqdh/cli/releases/download/v2.0.10/ollama-agent-cli-2.0.10.tgz"

func releaseJSON(b []byte) string {
	return fmt.Sprintf(`{"tag_name":"v2.0.10","draft":false,"prerelease":false,"assets":[{"name":"ollama-agent-cli-2.0.10.tgz","browser_download_url":"%s","digest":"sha256:%x","size":%d}]}`, assetURL, sha256.Sum256(b), len(b))
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHub(t *testing.T) {
	b := []byte("fixture")
	key, sign := signer(t)
	const dest = "https://release-assets.githubusercontent.com/file?token=test-only"
	for _, tc := range []struct {
		name, current, redirect, body, sig, want string
		calls                                    int
	}{
		{"verified", "2.0.9", dest, string(b), sign(b) + "\n", "2.0.10", 4},
		{"same", "2.0.10", "", "", "", "", 1},
		{"older", "2.0.11", "", "", "", "", 1},
		{"wrong host", "2.0.9", "https://github.com.example.org/", "", "", "", 2},
		{"wrong port", "2.0.9", "https://github.com:444/", "", "", "", 2},
		{"credentials", "2.0.9", "https://test-only@github.com/", "", "", "", 2},
		{"http", "2.0.9", "http://github.com/", "", "", "", 2},
		{"loop", "2.0.9", assetURL, "", "", "", 5},
		{"too big", "2.0.9", dest, "fixture!", "", "", 3},
		{"short", "2.0.9", dest, "fix", "", "", 3},
		{"wrong hash", "2.0.9", dest, "changed", "", "", 3},
		{"unsigned", "2.0.9", dest, string(b), "", "", 4},
		{"invalid", "2.0.9", dest, string(b), sign(nil), "", 4},
		{"sig limit", "2.0.9", dest, string(b), strings.Repeat(" ", 1024) + sign(b), "", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tr := transport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get("Authorization") != "" || r.UserAgent() != "Ollacode-updater" || r.Method != "GET" {
					t.Fatal("unexpected headers or method")
				}
				res := &http.Response{StatusCode: 200, Header: make(http.Header), Request: r}
				var body string
				switch r.URL.String() {
				case "https://api.github.com/repos/qqqqdh/cli/releases/latest":
					body = releaseJSON(b)
				case assetURL:
					res.StatusCode = 302
					res.Header.Set("Location", tc.redirect)
				case dest:
					body = tc.body
				case assetURL + ".sig":
					body = tc.sig
				default:
					t.Fatal("unexpected request")
				}
				res.Body = io.NopCloser(strings.NewReader(body))
				return res, nil
			})
			got, err := github(t.Context(), tr, tc.current, key)
			ok := tc.want != "" || tc.calls == 1
			if got != tc.want || (err == nil) != ok || calls != tc.calls || (err != nil && strings.Contains(err.Error(), "test-only")) {
				t.Fatalf("%q, %v, %d requests", got, err, calls)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, err := github(ctx, transport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	}), "2.0.9", key)
	if err != context.Canceled {
		t.Fatal(err)
	}
}
