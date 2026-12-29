package jscompat

import "regexp"

var vt = regexp.MustCompile(`[\x{1b}\x{9b}][\[\]()#;?]*(?:(?:(?:(?:;[-a-zA-Z\d/#&.:=?%@~_]+)*|[a-zA-Z\d]+(?:;[-a-zA-Z\d/#&.:=?%@~_]*)*)?(?:\x{07}|\x{1b}\x{5c}|\x{9c}))|(?:(?:\d{1,4}(?:;\d{0,4})*)?[\dA-PR-TZcf-ntqry=><~]))`)

// StripVTLegacy matches the older Node 22 control-sequence grammar.
func StripVTLegacy(s string) string { return vt.ReplaceAllString(s, "") }

var modernVT = regexp.MustCompile(`\x1b\](?s:.*?)(?:\x07|\x1b\\|\x{9c})|[\x1b\x{9b}][\[\]()#;?]*(?:\d{1,4}(?:[;:]\d{0,4})*)?[\dA-PR-TZcf-nq-uy=><~]`)

// StripVT matches Node 24.21 and later, including OSC terminators. It removes escape sequences, not every
// control character, so the screen still has to clean what it draws.
func StripVT(s string) string { return modernVT.ReplaceAllString(s, "") }
