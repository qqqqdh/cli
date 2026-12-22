package convo

import (
	"math"
	"regexp"
	"strconv"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var positive = regexp.MustCompile(`^[1-9][0-9]{0,7}$`)

func parseObject(v *jscompat.Value) *jscompat.Value {
	if v.Kind() == jscompat.String {
		v, _ = jscompat.Parse([]byte(v.Text()))
		v = v.Normalize()
	}
	if v.Kind() != jscompat.Object {
		return nil
	}
	return v
}

// copyObject returns an empty object for anything that is not one.
func copyObject(v *jscompat.Value) *jscompat.Value {
	if v.Kind() != jscompat.Object {
		return jscompat.NewObject()
	}
	return v.Clone()
}

// ParseToolCall repairs a call from a model. The call is always valid enough to store
// with its result; problem is the feedback for the model when it cannot run.
func ParseToolCall(raw *jscompat.Value) (call *jscompat.Value, problem string) {
	call = copyObject(raw)
	fn := copyObject(raw.Get("function"))
	name := jscompat.Trim(fn.Get("name").Text())
	args := jscompat.NewObject()
	if given := fn.Get("arguments"); given != nil {
		if parsed := parseObject(given); parsed != nil {
			args = parsed.Clone()
		} else {
			problem = "Expected a JSON object for function.arguments. Correct the arguments and retry."
		}
	}
	if name == "read_file" {
		// Some local providers send optional numbers as text.
		for _, key := range []string{"offset", "limit"} {
			v := args.Get(key)
			if v == nil {
				continue
			}
			if v.Kind() == jscompat.Null || v.Kind() == jscompat.String && v.Text() == "" {
				args.Delete(key)
			} else if positive.MatchString(v.Text()) {
				n, _ := strconv.Atoi(v.Text())
				_ = args.Set(key, n)
			}
		}
	}
	if name == "" {
		problem = `Missing function.name. Choose a named tool; use list_dir({"path":"."}) to inspect the project.`
		name = "invalid_tool_call"
	}
	_ = fn.Set("name", name)
	_ = fn.Set("arguments", args)
	_ = call.Set("function", fn)
	return call, problem
}

// Handler describes an advertised tool. Kind is "builtin", "router" or "mcp".
type Handler struct {
	Kind       string
	Parameters *jscompat.Value // JSON schema of a built-in tool
}

func integer(v *jscompat.Value) bool {
	n, ok := v.Num()
	return ok && n == math.Trunc(n)
}

// ToolInputError checks arguments before any permission question. "" means valid.
// resolve reports whether an MCP target exists.
func ToolInputError(name string, args *jscompat.Value, handlers map[string]Handler, resolve func(string) bool) string {
	h, ok := handlers[name]
	if !ok {
		return "Unknown tool '" + name + "'. Choose an advertised tool; for project files use list_dir, read_file or write_file."
	}
	switch h.Kind {
	case "builtin":
		for _, key := range h.Parameters.Get("required").Items() {
			if args.Get(key.Text()) == nil {
				return name + ` requires "` + key.Text() + `". Check the advertised parameters.`
			}
		}
		for _, key := range args.Keys() {
			v, want := args.Get(key), h.Parameters.Get("properties").Get(key).Get("type").Text()
			if want == "integer" && !integer(v) || want == "string" && v.Kind() != jscompat.String || want == "boolean" && v.Kind() != jscompat.Bool {
				return name + "." + key + " must be " + want + "."
			}
		}
		return ""
	case "router":
	default:
		return ""
	}
	if name == "mcp_search_tools" {
		if jscompat.Trim(args.Get("query").Text()) == "" {
			return `mcp_search_tools requires a nonempty query to search tool descriptions. To inspect a directory, call list_dir({"path":"."}) directly.`
		}
		if limit := args.Get("limit"); limit != nil {
			if n, _ := limit.Num(); !integer(limit) || n < 1 || n > 1<<53-1 {
				return "limit must be a positive integer."
			}
		}
		return ""
	}
	target := args.Get("name").Text()
	if jscompat.Trim(target) == "" {
		return name + ` requires the target tool name in "name". For local project files call list_dir, read_file or write_file directly.`
	}
	if !resolve(target) {
		return "Unknown MCP target '" + target + "'. Choose an exact server/tool name from a keyword search."
	}
	if nested := args.Get("arguments"); name == "mcp_call_tool" && nested != nil && parseObject(nested) == nil {
		return "mcp_call_tool.arguments must be a JSON object."
	}
	return ""
}
