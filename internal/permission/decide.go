package permission

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Request is one tool call as the permission rules see it.
type Request struct {
	Tool       string
	MCP        bool // a tool that belongs to an MCP server and is offered directly
	ReadOnly   bool // declared by Ollacode itself, never by an MCP server
	Edits      bool
	Provider   string
	Mode       string // ask, acceptEdits or auto; anything else asks
	Restricted bool
}

type Kind string

const (
	Allow Kind = "allow"
	Ask   Kind = "ask"
	Deny  Kind = "deny"
)

type Decision struct {
	Kind   Kind
	Reason string
}

// Category is the policy key that governs the call.
func (r Request) Category() string {
	switch {
	case r.MCP || strings.HasPrefix(r.Tool, "mcp_"):
		return "mcp"
	case r.Tool == "run_shell":
		return "shell"
	case r.Edits:
		return "write"
	}
	return "read"
}

// Decide applies restricted mode, the user policy, the permission mode and earlier
// approvals, in that order. It touches neither the screen nor the disk.
func Decide(r Request, p config.Policy, approved bool) Decision {
	if r.Restricted {
		if reason := restricted(r); reason != "" {
			return Decision{Deny, reason}
		}
	}
	if key := r.Category(); p.Denied(key) {
		return Decision{Deny, "사용자 정책으로 차단 · " + r.Provider + " / " + key}
	}
	// What an MCP server says about its own tools (readOnlyHint) is not trusted.
	readOnly := r.ReadOnly && !r.MCP && r.Tool != "mcp_call_tool"
	if readOnly || r.Mode == "auto" || r.Mode == "acceptEdits" && r.Edits || approved {
		return Decision{Kind: Allow}
	}
	return Decision{Kind: Ask}
}

func restricted(r Request) string {
	switch {
	case r.MCP:
		return "제한 모드에서 MCP 차단"
	case r.Tool == "run_shell", r.Tool == "glob", r.Tool == "grep", strings.HasPrefix(r.Tool, "mcp_"):
		return "제한 모드에서 셸·검색·MCP를 사용할 수 없습니다."
	case r.Tool == "read_file", r.Tool == "list_dir", r.Tool == "edit_file", r.Tool == "write_file":
		return ""
	}
	return "제한 모드에서 허용되지 않은 도구"
}

var restrictedName = regexp.MustCompile(`:|[ .]$|\.(pem|key|pfx|p12)$`)

// RestrictedPath is the part of restricted mode that has to look at the disk.
func RestrictedPath(cwd, p string) error {
	base, err := jscompat.Realpath(cwd)
	if err != nil {
		return err
	}
	blocked := errors.New("제한 경로")
	abs, err := resolve(base, p)
	if err != nil {
		return blocked
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil || filepath.IsAbs(rel) {
		return blocked
	}
	if rel == "." {
		return nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts {
		if strings.HasPrefix(part, ".") || restrictedName.MatchString(lowerASCII(part)) {
			return blocked
		}
	}
	at := base
	for _, part := range parts {
		at = filepath.Join(at, part)
		if err := plain(at, errors.New("제한 파일")); err != nil {
			return err
		}
	}
	return nil
}

// ApprovalKey binds "always allow" to the exact folder, provider, tool and arguments.
func ApprovalKey(cwd, provider, label string, args json.RawMessage) string {
	h := sha256.New()
	for _, part := range [][]byte{[]byte("["), jscompat.NewString(cwd).Bytes(), []byte(","), jscompat.NewString(provider).Bytes(),
		[]byte(","), jscompat.NewString(label).Bytes(), []byte(","), args, []byte("]")} {
		h.Write(part)
	}
	return label + " #" + hex.EncodeToString(h.Sum(nil))
}
