package jscompat

import "regexp"

// The first branch takes a whole OSC sequence, up to BEL, ESC \ or ST.
var vt = regexp.MustCompile(`\x{1b}\][\s\S]*?(?:\x{07}|\x{1b}\x{5c}|\x{9c})|[\x{1b}\x{9b}][\[\]()#;?]*(?:\d{1,4}(?:[;:]\d{0,4})*)?[\dA-PR-TZcf-nq-uy=><~]`)

// StripVT is util.stripVTControlCharacters as of Node 24.21. Older versions, such as
// 24.19, use another pattern that leaves parts of some OSC sequences behind. It removes
// escape sequences, not every control character, so the screen still has to clean what
// it draws.
func StripVT(s string) string { return vt.ReplaceAllString(s, "") }
