package team

import (
	"context"
	"errors"

	"github.com/qqqqdh/ollacode/internal/config"
)

type RecoveryAction string

const (
	RecoveryKeep    RecoveryAction = "완료 · 유지"
	RecoveryRetry   RecoveryAction = "실패 · 재시도"
	RecoveryPending RecoveryAction = "미실행 · 후속 실행"
	RecoveryBlocked RecoveryAction = "복구 차단"
)

type WorkerRecovery struct {
	Name   string
	Action RecoveryAction
}

// RecoveryPreview describes a single inspection. Resume always validates again.
type RecoveryPreview struct {
	Ready    bool
	Reason   string
	Workers  []WorkerRecovery
	Messages int
}

// Keep the underlying Resume error separate from the safe, fixed preview text.
type recoveryBlock struct {
	error
	reason string
}

func (b *recoveryBlock) Unwrap() error { return b.error }

func blocked(reason string, err error) error {
	return &recoveryBlock{err, reason}
}

// InspectRecovery only reads the stopped team. A validation failure blocks all
// workers. Invalid arguments and cancellation return an error and no preview.
func InspectRecovery(ctx context.Context, root, id string, home config.Home) (RecoveryPreview, error) {
	r, err := loadStopped(ctx, root, id, home)
	if ctx.Err() != nil {
		return RecoveryPreview{}, ctx.Err()
	}
	var preview RecoveryPreview
	if err != nil {
		var block *recoveryBlock
		if !errors.As(err, &block) || errors.Is(err, context.DeadlineExceeded) {
			return RecoveryPreview{}, err
		}
		preview.Reason = block.reason
	} else {
		preview.Ready = true
		preview.Messages = len(r.mail.history)
	}
	for _, name := range workers {
		action := RecoveryBlocked
		if preview.Ready {
			switch {
			case r.state.Workers[name] == nil:
				action = RecoveryPending
			case r.state.Workers[name].Error != "":
				action = RecoveryRetry
			default:
				action = RecoveryKeep
			}
		}
		preview.Workers = append(preview.Workers, WorkerRecovery{name, action})
	}
	return preview, nil
}
