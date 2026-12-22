package convo

import (
	"errors"
	"regexp"
	"slices"
	"strconv"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Pending holds requests entered while another one runs. It has one owner and does no
// locking. An interrupted queue stays paused until the user resumes it.
type Pending struct {
	Items    []string
	Paused   bool
	priority bool
}

// Take removes the request to run next.
func (p *Pending) Take() (string, bool) {
	if p.Paused && !p.priority {
		return "", false
	}
	p.priority = false
	if len(p.Items) == 0 {
		p.Paused = false
		return "", false
	}
	next := p.Items[0]
	p.Items = slices.Clone(p.Items[1:])
	if len(p.Items) == 0 {
		p.Paused = false
	}
	return next, true
}

// StopReason says how the running request was interrupted.
type StopReason int

const (
	StopPause    StopReason = iota // Esc, Ctrl+P: keep the queue but hold it
	StopPriority                   // Tab: run the request just put first, then hold
	StopAll                        // Ctrl+X: drop everything
)

func (p *Pending) Stop(reason StopReason) {
	if reason == StopAll {
		p.Items = nil
	}
	p.priority = reason == StopPriority
	if !p.priority {
		p.Paused = len(p.Items) > 0
	}
}

var (
	pendingArg = regexp.MustCompile(`(?s)^([^` + jscompat.Space + `]+)(?:[` + jscompat.Space + `]+([0-9]+))?(?:[` + jscompat.Space + `]+(.*))?$`)
	command    = regexp.MustCompile(`^[` + jscompat.Space + `]*[!#/]`)
)

const pendingUsage = "/pending [pause|resume|clear|first 번호|remove 번호|edit 번호 요청]"

// Command runs the argument of "/pending". Numbers count from 1.
func (p *Pending) Command(arg string) error {
	m := pendingArg.FindStringSubmatch(arg)
	if m == nil {
		return errors.New(pendingUsage)
	}
	switch m[1] {
	case "clear":
		*p = Pending{}
		return nil
	case "resume", "pause":
		p.Paused = m[1] == "pause"
		return nil
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n < 1 || n > len(p.Items) {
		return errors.New("예약 번호를 확인하세요.")
	}
	i := n - 1
	switch m[1] {
	case "edit":
		text := jscompat.Trim(m[3])
		if text == "" || command.MatchString(text) {
			return errors.New("명령 대신 대화 요청을 입력하세요.")
		}
		p.Items = slices.Clone(p.Items)
		p.Items[i] = text
	case "remove":
		p.Items = slices.Delete(slices.Clone(p.Items), i, i+1)
	case "first":
		item := p.Items[i]
		p.Items = slices.Insert(slices.Delete(slices.Clone(p.Items), i, i+1), 0, item)
	default:
		return errors.New(pendingUsage)
	}
	if len(p.Items) == 0 {
		p.Paused = false
	}
	return nil
}

// Restore queues the requests of an interrupted session, paused. A recovered command is
// marked as text so that it can never run by itself.
func (p *Pending) Restore(request string, items []string) {
	p.Items = nil
	for _, s := range append([]string{request}, items...) {
		if s == "" {
			continue
		}
		if command.MatchString(s) {
			s = "복구된 요청 검토 · " + s
		}
		p.Items = append(p.Items, s)
	}
	p.Paused, p.priority = true, false
}
