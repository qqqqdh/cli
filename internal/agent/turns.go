package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Turns has one owner (the input loop). The worker only sees its Turn.
// A cancelled worker retains the slot until Finish, so Agent never overlaps.
type Turns struct {
	convo.Pending
	active *Turn
}

type Turn struct {
	Context context.Context
	Text    string
	cancel  context.CancelFunc
}

func (q *Turns) Submit(text string, priority bool) error {
	text = jscompat.Trim(text)
	if text == "" || strings.ContainsAny(text[:1], "!#/") {
		return errors.New("대화 요청을 입력하세요. 명령은 예약할 수 없습니다.")
	}
	if len(q.Items) >= 8 {
		return errors.New("예약이 8건입니다. 초안은 유지됩니다.")
	}
	if priority || q.active == nil && q.Paused {
		q.Items = append([]string{text}, q.Items...)
		q.Stop(convo.StopPriority)
		if q.active != nil {
			q.active.cancel()
		}
	} else {
		q.Items = append(q.Items, text)
	}
	return nil
}

func (q *Turns) Pause() {
	if len(q.Items) > 0 {
		q.Stop(convo.StopPause)
	}
}

func (q *Turns) Interrupt(all bool) {
	if all {
		q.Stop(convo.StopAll)
	} else {
		q.Stop(convo.StopPause)
	}
	if q.active != nil {
		q.active.cancel()
	}
}

func (q *Turns) Next(ctx context.Context) *Turn {
	if q.active != nil || ctx.Err() != nil {
		return nil
	}
	text, ok := q.Take()
	if !ok {
		return nil
	}
	child, cancel := context.WithCancel(ctx)
	q.active = &Turn{child, text, cancel}
	return q.active
}

func (q *Turns) Accepts(turn *Turn) bool {
	return turn != nil && turn == q.active && turn.Context.Err() == nil
}

func (q *Turns) Finish(turn *Turn, failed bool) {
	if turn == nil || turn != q.active {
		return
	}
	if failed && turn.Context.Err() == nil {
		q.Pause()
	}
	turn.cancel()
	q.active = nil
}
