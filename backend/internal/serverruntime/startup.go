package serverruntime

import (
	"context"
	"errors"
	"time"
)

type startupResult[T any] struct {
	value T
	err   error
}

// Initialize bounds cold-start construction without leaving a startup deadline
// inside a credential refresh source used by future requests. Dispose cancels
// that lifetime only after accepted HTTP work has drained.
func Initialize[T any](ctx context.Context, bound time.Duration, build func(context.Context) (T, error)) (T, context.CancelFunc, error) {
	var zero T
	if ctx.Err() != nil {
		return zero, func() {}, errors.New("service startup was canceled")
	}
	if bound <= 0 || bound > 120*time.Second {
		return zero, func() {}, errors.New("invalid startup bound")
	}
	startup, cancelStartup := context.WithTimeout(ctx, bound)
	defer cancelStartup()
	lifetime, cancelLifetime := context.WithCancel(context.WithoutCancel(ctx))
	result := make(chan startupResult[T])
	go func() {
		value, err := build(lifetime)
		select {
		case result <- startupResult[T]{value, err}:
		case <-startup.Done():
			if closer, ok := any(value).(interface{ Close() error }); err == nil && ok {
				_ = closer.Close()
			}
		}
	}()
	select {
	case built := <-result:
		if startup.Err() != nil {
			cancelLifetime()
			if closer, ok := any(built.value).(interface{ Close() error }); built.err == nil && ok {
				go func() { _ = closer.Close() }()
			}
			return zero, func() {}, errors.New("service startup exceeded its bound or was canceled")
		}
		if built.err != nil {
			cancelLifetime()
			return zero, func() {}, built.err
		}
		return built.value, cancelLifetime, nil
	case <-startup.Done():
		cancelLifetime()
		return zero, func() {}, errors.New("service startup exceeded its bound or was canceled")
	}
}
