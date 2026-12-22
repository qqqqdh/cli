package jscompat

import "regexp"

var vt = regexp.MustCompile(`[\x{1b}\x{9b}][\[\]()#;?]*(?:(?:(?:(?:;[-a-zA-Z\d/#&.:=?%@~_]+)*|[a-zA-Z\d]+(?:;[-a-zA-Z\d/#&.:=?%@~_]*)*)?(?:\x{07}|\x{1b}\x{5c}|\x{9c}))|(?:(?:\d{1,4}(?:;\d{0,4})*)?[\dA-PR-TZcf-ntqry=><~]))`)

// StripVT is util.stripVTControlCharacters. It removes escape sequences, not every
// control character, so the screen still has to clean what it draws.
func StripVT(s string) string { return vt.ReplaceAllString(s, "") }
