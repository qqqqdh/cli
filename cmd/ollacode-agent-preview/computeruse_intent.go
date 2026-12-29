package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var shortcutSuffix = regexp.MustCompile("(?i)\\s*\\((?:ctrl|alt|shift|cmd|win)\\+[^()]+\\)$")
var repeatWords = regexp.MustCompile("(?:^|[^0-9가-힣])([0-9]+|한|두|세|네|다섯|여섯|일곱|여덟|아홉|열|열한|열두)\\s*(번|회|단계)(만|씩|을|를)?(\\s*더)?(?:$|[^가-힣0-9]|눌|클릭)")
var explicitPress = regexp.MustCompile("(?i)클릭|누르|눌|버튼|선택|click|press|invoke|select")
var desktopLiteral = regexp.MustCompile(`[0-9]|"[^"]+"|“[^”]+”`)
var riskyDesktop = regexp.MustCompile("(?i)close|minimi[sz]e|maximi[sz]e|sign[ -]?(in|out)|log[ -]?(in|out)|password|delete|remove|send|pay|purchase|confirm|otp|enable extensions|reload|submit|install|publish|최소화|최대화|닫기|로그인|로그아웃|비밀|삭제|전송|결제|구매|인증|동의|제출|설치")

func desktopBody(goal string) string {
	if _, s, ok := strings.Cut(goal, "에서 "); ok {
		return s
	}
	return goal
}

// Keep labels intact for live matching. A shortcut suffix is presentation only.
func displayChoice(label string) string {
	if s := shortcutSuffix.ReplaceAllString(label, ""); s != "" {
		return s
	}
	return label
}

func labelPosition(goal, label string) int {
	s, l := goal, strings.TrimSpace(label)
	if l == "" {
		return -1
	}
	for start := 0; start < len(s); {
		i := start
		for i+len(l) <= len(s) && !strings.EqualFold(s[i:i+len(l)], l) {
			i++
		}
		if i+len(l) > len(s) {
			return -1
		}
		prev, _ := utf8.DecodeLastRuneInString(s[:i])
		tail := s[i+len(l):]
		next, _ := utf8.DecodeRuneInString(tail)
		word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
		if (i == 0 || !word(prev)) && (!word(next) || strings.ContainsRune("은는이가을를에로와과만도으버해하", next)) {
			return i
		}
		start = i + len(l)
	}
	return -1
}

func filterDesktop(goal string, choices []desktopChoice) []desktopChoice {
	var out []desktopChoice
	for i, c := range choices {
		if riskyDesktop.MatchString(c.Label) && labelPosition(goal, displayChoice(c.Label)) < 0 {
			continue
		}
		duplicate := false
		for j, d := range choices {
			if i != j && c.Action == d.Action && strings.EqualFold(displayChoice(c.Label), displayChoice(d.Label)) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, c)
		}
	}
	return out
}

func verifyBoundIntent(goal string, b *desktopBinding, p desktopPlan) error {
	if err := verifyDesktopIntent(goal, p); err != nil {
		return err
	}
	body := desktopBody(goal)
	type mention struct {
		pos   int
		label string
	}
	var buttons, fields []mention
	for _, c := range b.choices {
		i := labelPosition(body, displayChoice(c.Label))
		if i < 0 {
			continue
		}
		if c.Action == "invoke" {
			buttons = append(buttons, mention{i, c.Label})
		} else {
			fields = append(fields, mention{i, c.Label})
		}
	}
	order := func(a, b mention) int { return a.pos - b.pos }
	slices.SortFunc(buttons, order)
	slices.SortFunc(fields, order)
	var clicks []string
	for _, s := range p.Actions {
		if s["action"] == "invoke" {
			clicks = append(clicks, s["control"].(string))
		}
	}
	bad := errors.New("요청한 버튼의 대상, 순서 또는 반복 횟수와 계획이 다릅니다")
	if len(clicks) == len(p.Actions) {
		// Exclude button labels and repeat counts before checking for omitted values.
		rest := body
		for _, x := range slices.Backward(buttons) {
			end := x.pos + len(displayChoice(x.label))
			if end > len(rest) {
				return bad
			}
			rest = rest[:x.pos] + rest[end:]
		}
		if desktopLiteral.MatchString(repeatWords.ReplaceAllString(rest, " ")) {
			return errors.New("입력값이 있지만 입력 단계가 없습니다")
		}
	}
	// A translated button name can be absent. Require a press request in
	// that case, and never infer permission to press it repeatedly.
	if len(buttons) == 0 && len(clicks) > 0 && (!explicitPress.MatchString(body) || len(clicks) > 1) {
		return bad
	}
	if len(buttons) > 0 {
		var expected []string
		for i, x := range buttons {
			end := len(body)
			if i+1 < len(buttons) {
				end = buttons[i+1].pos
			}
			clause := body[x.pos:end]
			if len(buttons) == 1 {
				clause = body
			}
			count := 0
			for _, m := range repeatWords.FindAllStringSubmatch(clause, -1) {
				n, e := strconv.Atoi(m[1])
				if e != nil {
					n = map[string]int{"한": 1, "두": 2, "세": 3, "네": 4, "다섯": 5, "여섯": 6, "일곱": 7, "여덟": 8, "아홉": 9, "열": 10, "열한": 11, "열두": 12}[m[1]]
				}
				if n < 1 || n > 12 {
					return bad
				}
				if m[4] != "" && count == 0 {
					count = 1
				}
				count += n
			}
			if count == 0 {
				count = 1
			}
			for range count {
				expected = append(expected, x.label)
			}
		}
		if !slices.Equal(clicks, expected) {
			return bad
		}
	}
	for i, x := range fields {
		end := len(body)
		if i+1 < len(fields) {
			end = fields[i+1].pos
		}
		start := x.pos + len(displayChoice(x.label))
		if start > end {
			return errors.New("입력란 이름이 겹칩니다")
		}
		clause := body[start:end]
		found := false
		for _, a := range p.Actions {
			if a["action"] != "set" {
				continue
			}
			if a["control"] == x.label {
				found = true
				if labelPosition(clause, a["text"].(string)) < 0 {
					return fmt.Errorf("입력란 %q의 값이 요청과 다릅니다", x.label)
				}
			} else if len(fields) > 1 && !slices.ContainsFunc(fields, func(f mention) bool { return f.label == a["control"] }) {
				return errors.New("명시되지 않은 입력란")
			}
		}
		if !found {
			return fmt.Errorf("요청한 입력란 %q 누락", x.label)
		}
	}
	return nil
}

func mappingWarning(goal string, choices []desktopChoice, plan desktopPlan) string {
	var fields []string
	for _, c := range choices {
		if c.Action == "set" {
			fields = append(fields, fmt.Sprintf("%q", c.Label))
		}
	}
	if len(fields) < 2 {
		return ""
	}
	body := desktopBody(goal)
	var warnings strings.Builder
	for i, step := range plan.Actions {
		if step["action"] != "set" {
			continue
		}
		label := step["control"].(string)
		if labelPosition(body, displayChoice(label)) < 0 {
			fmt.Fprintf(&warnings, "%d. %q ← %q · 요청에 이 입력란 이름이 없습니다.\n", i+1, label, step["text"])
		}
	}
	if warnings.Len() == 0 {
		return ""
	}
	return fmt.Sprintf("요청 %q\n%s입력 후보 %s\n위 입력 대상이 맞습니까?", body, warnings.String(), strings.Join(fields, ", "))
}

func desktopSummary(actions []map[string]any) string {
	var s strings.Builder
	for i, a := range actions {
		if a["action"] == "set" {
			fmt.Fprintf(&s, "%d. %q ← %q\n", i+1, a["control"], a["text"])
		} else {
			fmt.Fprintf(&s, "%d. 버튼 %q 누르기\n", i+1, a["control"])
		}
	}
	return s.String()
}
func desktopBudget(prompt string, b *desktopBinding) int {
	_, body, _ := strings.Cut(prompt, "Request: ")
	body = desktopBody(body)
	if len(body) > 180 {
		return 768
	}
	if len(body) > 90 || strings.Count(body, ",") >= 2 {
		return 256
	}
	for _, c := range b.choices {
		if c.Action == "set" {
			return 128
		}
	}
	return 96
}
