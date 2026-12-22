// Package codenav answers questions about source code as an MCP server on stdio: it
// indexes Go files itself and asks installed language servers about the others.
package codenav

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

type object = map[string]any
type args map[string]any

func (a args) str(key string) string { v, _ := a[key].(string); return v }
func (a args) num(key string, fallback int) int {
	if v, ok := a[key].(float64); ok {
		return int(v)
	}
	return fallback
}

type tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       object `json:"inputSchema"`
}

func schema(spec string) object {
	props := object{}
	required := []string{}
	for _, token := range strings.Fields(spec) {
		key, kind, _ := strings.Cut(token, ":")
		if strings.HasSuffix(key, "!") {
			key = strings.TrimSuffix(key, "!")
			required = append(required, key)
		}
		props[key] = object{"type": kind}
	}
	return object{"type": "object", "properties": props, "required": required}
}

type server struct {
	root  *os.Root
	path  string
	tools []tool
}

func (s *server) call(name string, a args) (string, error) {
	for _, t := range s.tools {
		if t.Name != name {
			continue
		}
		for _, key := range t.Input["required"].([]string) {
			if _, ok := a[key]; !ok {
				return "", fmt.Errorf("missing %s", key)
			}
		}
		for key, def := range t.Input["properties"].(object) {
			value, exists := a[key]
			if !exists {
				continue
			}
			switch def.(object)["type"] {
			case "string":
				if _, ok := value.(string); !ok {
					return "", fmt.Errorf("%s must be a string", key)
				}
			case "integer":
				n, ok := value.(float64)
				if !ok || n != math.Trunc(n) || math.Abs(n) >= 1<<53 {
					return "", fmt.Errorf("%s must be an integer", key)
				}
			}
		}
		if name == "lsp" {
			return s.lspTool(a)
		}
		return s.graphTool(name, a)
	}
	return "", fmt.Errorf("unknown tool: %s", name)
}

type request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func rpcError(id json.RawMessage, code int, msg string) object {
	return object{"jsonrpc": "2.0", "id": id, "error": object{"code": code, "message": msg}}
}
func (s *server) handle(line []byte) object {
	var r request
	if !json.Valid(line) {
		return rpcError(nil, -32700, "Parse error")
	}
	if err := json.Unmarshal(line, &r); err != nil || r.Version != "2.0" || r.Method == "" {
		return rpcError(nil, -32600, "Invalid Request")
	}
	if r.ID == nil {
		return nil
	}
	var params struct {
		Version   string `json:"protocolVersion"`
		Name      string `json:"name"`
		Arguments args   `json:"arguments"`
	}
	if len(r.Params) > 0 {
		if err := json.Unmarshal(r.Params, &params); err != nil {
			return rpcError(r.ID, -32602, "Invalid params")
		}
	}
	var result any
	switch r.Method {
	case "initialize":
		version := params.Version
		switch version {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-11-25"
		}
		result = object{"protocolVersion": version, "capabilities": object{"tools": object{"listChanged": false}}, "serverInfo": object{"name": "ollacode-code-nav", "version": "0.1.0"}}
	case "ping":
		result = object{}
	case "tools/list":
		tools := make([]object, 0, len(s.tools))
		for _, t := range s.tools {
			tools = append(tools, object{"name": t.Name, "description": t.Description, "inputSchema": t.Input, "annotations": object{"readOnlyHint": true}})
		}
		result = object{"tools": tools}
	case "tools/call":
		out, err := s.call(params.Name, params.Arguments)
		if err != nil {
			out = err.Error()
		}
		result = object{"content": []object{{"type": "text", "text": out}}, "isError": err != nil}
	default:
		return rpcError(r.ID, -32601, "Method not found")
	}
	return object{"jsonrpc": "2.0", "id": r.ID, "result": result}
}

// Serve answers requests about the folder work until in ends.
func Serve(in io.Reader, out io.Writer, work string) error {
	abs, err := filepath.Abs(work)
	if err != nil {
		return err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return err
	}
	defer root.Close()
	s := server{root, abs, append(graphCatalog(), lspCatalog()...)}
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 65536), 32<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for lines.Scan() {
		if len(strings.TrimSpace(lines.Text())) == 0 {
			continue
		}
		if reply := s.handle(lines.Bytes()); reply != nil {
			if err := enc.Encode(reply); err != nil {
				return err
			}
		}
	}
	return lines.Err()
}
