package update

import (
	"errors"
	"net/http"
	"testing"

	"github.com/qqqqdh/ollacode/internal/egress"
)

type refuseTransport struct{ used *bool }

func (r refuseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	*r.used = true
	return nil, errors.New("network used")
}

func TestStrictBlocksDownload(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	used := false
	client := &http.Client{Transport: refuseTransport{&used}}
	var target string
	egress.Set(true, func(_, host string) { target = host })
	_, err := download(t.Context(), client, "https://user:token@objects.example.invalid/asset?sig=abc", 10)
	// The host only: never the credentials or the signed query.
	if !errors.Is(err, egress.ErrBlocked) || used || target != "objects.example.invalid" {
		t.Fatal(err, used, target)
	}
}
