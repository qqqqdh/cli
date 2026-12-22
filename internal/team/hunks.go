package team

import (
	"regexp"
	"strings"
)

var (
	fileStart = regexp.MustCompile("(?m)^diff --git ")
	hunkStart = regexp.MustCompile("(?m)^@@ -[0-9]")
	wholeFile = regexp.MustCompile("(?m)^(new file|deleted file|rename |copy |old mode|new mode|GIT binary)")
)

func parts(s string, start *regexp.Regexp) []string {
	var out []string
	last := 0
	for _, pos := range start.FindAllStringIndex(s, -1) {
		if pos[0] > last {
			out = append(out, s[last:pos[0]])
		}
		last = pos[0]
	}
	return append(out, s[last:])
}

// SplitHunks only permits partial edits of ordinary files with multiple hunks.
func SplitHunks(file string) (string, []string) {
	if !strings.HasPrefix(file, "diff --git ") || wholeFile.MatchString(file) {
		return "", nil
	}
	p := parts(file, hunkStart)
	if len(p) < 3 || !strings.Contains(p[0], "\n--- a/") || !strings.Contains(p[0], "\n+++ b/") {
		return "", nil
	}
	return p[0], p[1:]
}

// ApprovedSubset accepts only original bytes, once each, in their original order.
func ApprovedSubset(diff, chosen string) bool {
	if chosen == "" {
		return false
	}
	files := parts(diff, fileStart)
	for _, part := range parts(chosen, fileStart) {
		line, _, _ := strings.Cut(part, "\n")
		for len(files) > 0 {
			first, _, _ := strings.Cut(files[0], "\n")
			if first == line {
				break
			}
			files = files[1:]
		}
		if len(files) == 0 {
			return false
		}
		full := files[0]
		files = files[1:]
		if full == part {
			continue
		}
		header, chunks := SplitHunks(full)
		rest, ok := strings.CutPrefix(part, header)
		if !ok || len(chunks) == 0 {
			return false
		}
		for _, h := range parts(rest, hunkStart) {
			for len(chunks) > 0 && chunks[0] != h {
				chunks = chunks[1:]
			}
			if len(chunks) == 0 {
				return false
			}
			chunks = chunks[1:]
		}
	}
	return true
}
