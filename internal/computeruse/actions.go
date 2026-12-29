package computeruse

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func Physical(action string) bool {
	switch action {
	case "click", "key", "scroll", "drag", "pointclick":
		return true
	}
	return false
}

func Actions(physical bool) []string {
	if physical {
		return []string{"click", "key", "scroll", "drag", "pointclick"}
	}
	return []string{"windows", "inspect", "set", "invoke", "screenshot"}
}

// Schema is shared by individual tools and constrained Ollama plans.
// Plans use a single window name. Only the executor may resolve it to a token.
func Schema(action string, plan bool) map[string]any {
	props := map[string]any{}
	required := []string{}
	if plan {
		props["action"] = map[string]any{"type": "string", "enum": []string{action}}
		required = append(required, "action")
	}
	for _, k := range strings.Fields(parameters[action]) {
		if k == "window" && plan {
			continue
		}
		typ := "integer"
		if k == "window" || k == "control" || k == "text" {
			typ = "string"
		}
		props[k] = map[string]string{"type": typ}
		required = append(required, k)
	}
	return map[string]any{"type": "object", "properties": props, "additionalProperties": false, "required": required}
}

// Arguments never infer a target or action. Discard redundant known fields
// on read calls and unused empty placeholders, but reject conflicting writes.
func Arguments(action string, raw []byte) (Request, error) {
	keys, ok := parameters[action]
	var values map[string]any
	if !ok || json.Unmarshal(raw, &values) != nil || values == nil {
		return Request{}, invalid
	}
	for k, v := range values {
		if k == "action" && v == action {
			continue
		}
		if !slices.Contains(strings.Fields(keys), k) {
			switch k {
			case "x", "y", "to_x", "to_y", "control", "steps", "text", "window":
				if action == "windows" || v == nil || v == "" || v == float64(0) {
					delete(values, k)
					continue
				}
			}
			return Request{}, fmt.Errorf("%s: unexpected %s; use only [%s]", action, k, keys)
		}
		if k != "window" && k != "control" && k != "text" {
			if s, ok := v.(string); ok {
				if n, e := strconv.Atoi(strings.TrimSpace(s)); e == nil {
					values[k] = n
				}
			}
		}
	}
	values["action"] = action
	b, err := json.Marshal(values)
	if err != nil {
		return Request{}, invalid
	}
	r, err := Parse(b)
	if err != nil {
		return Request{}, fmt.Errorf("%s requires [%s] with exact observed tokens and valid values", action, keys)
	}
	return r, nil
}
