package text

import (
	"strings"

	"github.com/rivo/uniseg"
)

// DraftTail measures only the visible end of a draft. Leave room for combining marks.
func DraftTail(draft []rune, width int) string {
	if width <= 0 {
		return ""
	}
	t := strings.ReplaceAll(string(draft[max(0, len(draft)-4*width):]), "\n", "↵")
	excess := uniseg.StringWidth(t) - width
	for excess > 0 && t != "" {
		_, rest, cells, _ := uniseg.FirstGraphemeClusterInString(t, -1)
		excess -= cells
		t = rest
	}
	return t
}
