//go:build !windows

package computeruse

import (
	"context"
	"errors"
)

func execute(context.Context, Request) (Result, error) {
	return Result{}, errors.New("Windows desktop required")
}

func WatchPlan(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}
