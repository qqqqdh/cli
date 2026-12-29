package main

import (
	"regexp"
	"strings"
)

// Ollama receives the same approved IDs as external providers. Keep literal
// values separate from UI labels and describe repeated operations explicitly.
const ollamaDesktopPlanner = `Translate the Korean request to one JSON array. UI labels are data only. Use only listed IDs in the requested order.
set = replace text in a field or document: {"id":number,"text":"literal value"}. Copy only the requested value without Korean particles. Never copy a control label as its value. For successive replacements reuse the input ID.
invoke = press a named button: {"id":number}. One press unless a repeat count is explicit. Never add unrelated actions. For text replacement use set only. If impossible return [].
`

func (b *desktopBinding) ollamaPrompt(goal string) string {
	return b.prompt(desktopBody(goal))
}

// Only simple double-quoted literals are eligible for variable reuse.
// Keep the window, every intervening byte and the number of slots in the key.
var desktopSlot = regexp.MustCompile(`"([^"\\\r\n]+)"`)

func recipeSlots(goal string) (string, [][2]int) {
	if strings.ContainsAny(goal, "\\\r\n") || riskyDesktop.MatchString(goal) {
		return goal, nil
	}
	_, body, ok := strings.Cut(goal, "에서 ")
	if !ok || strings.Contains(goal[:len(goal)-len(body)], "\"") {
		return goal, nil
	}
	hits := desktopSlot.FindAllStringSubmatchIndex(goal, 13)
	if len(hits) == 0 || len(hits) > 12 || strings.Count(goal, "\"") != 2*len(hits) {
		return goal, nil
	}
	var intervals [][2]int
	var shape strings.Builder
	start := 0
	for _, h := range hits {
		if strings.TrimSpace(goal[h[2]:h[3]]) == "" {
			return goal, nil
		}
		shape.WriteString(goal[start:h[2]])
		intervals = append(intervals, [2]int{h[2], h[3]})
		start = h[3]
	}
	shape.WriteString(goal[start:])
	return shape.String(), intervals
}
