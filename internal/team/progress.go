package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qqqqdh/ollacode/internal/config"
)

// Progress contains only display data, independent of the running workers.
type Progress struct {
	ID, Status, Message string
	Rows                []WorkerProgress
}
type WorkerProgress struct {
	Name, Provider, Task, Changes, Error string
	Started, Ended                       int64
	Pending                              []string
	Unconfirmed                          int
}

func (s *record) progress(id string) Progress {
	p := Progress{ID: id, Status: mailText(s.Status)}
	if s.MailError != "" {
		p.Message = mailText(s.MailError)
	} else if n := len(s.Messages); n > 0 {
		p.Message = mailText(s.Messages[n-1])
	}
	if s.Mail != nil {
		if n := len(s.Mail.Items); n > 0 {
			p.Message = s.Mail.Items[n-1].line()
		}
		if s.Mail.Warning != "" {
			p.Message = mailText(s.Mail.Warning)
		}
	}
	if s.Uncollected > 0 {
		p.Message = fmt.Sprintf("미전달 사용자 메시지 %d건 · 아직 수집되지 않음", s.Uncollected)
	}
	pending := s.Mail.pending("")
	for _, name := range workers {
		w := WorkerProgress{Name: name, Provider: name, Task: mailText(s.Plan[name].Task)}
		if a := s.Workers[name]; a != nil {
			w.Provider = mailText(a.Provider)
			w.Started, w.Ended = a.Started, a.Ended
			w.Error, w.Changes = mailText(a.Error), mailText(a.Changes)
		}
		w.Provider = mailText(s.Roster.label(w.Provider))
		if s.Mail != nil {
			for _, n := range pending {
				if n.To == name {
					w.Pending = append(w.Pending, n.line())
					if n.Ack == 0 {
						w.Unconfirmed++
					}
				}
			}
		}
		p.Rows = append(p.Rows, w)
	}
	return p
}

func Snapshot(ctx context.Context, home config.Home, cwd, id string) (Progress, error) {
	if !teamID.MatchString(id) {
		return Progress{}, errors.New("/team monitor ID")
	}
	body, err := History(ctx, home, cwd, id)
	if err != nil {
		return Progress{}, err
	}
	var s record
	if err = json.Unmarshal([]byte(body), &s); err != nil {
		return Progress{}, err
	}
	return s.progress(id), nil
}
