// Package lifecycle integrates Uber Fx into the agent runtime. Users do not
// interact with this package directly: it registers OnStart/OnStop/io.Closer
// hooks of tools and internal components in the Fx lifecycle.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os/signal"
	"syscall"

	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"

	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// Lifecycle is the Fx lifecycle (re-exported for internal runtime use).
type Lifecycle = fx.Lifecycle

// Hook is an Fx lifecycle hook.
type Hook = fx.Hook

// Shutdowner allows triggering graceful shutdown from anywhere in the app.
type Shutdowner = fx.Shutdowner

// Option is an Fx application option.
type Option = fx.Option

// HookSource is implemented by tools/components that want to participate in
// the process lifecycle.
type HookSource interface {
	OnStart(context.Context) error
	OnStop(context.Context) error
}

// RegisterTool registers a tool's OnStart/OnStop/Close hooks in the Fx
// lifecycle. Order: OnStart in registration order, OnStop in reverse (Fx);
// Close is called after OnStop.
func RegisterTool(lc fx.Lifecycle, name string, tool any) {
	if tool == nil {
		return
	}

	if h, ok := tool.(HookSource); ok {
		lc.Append(fx.Hook{
			OnStart: func(ctx context.Context) error {
				if err := h.OnStart(ctx); err != nil {
					return fmt.Errorf("tool %s: start: %w", name, err)
				}
				return nil
			},
			OnStop: func(ctx context.Context) error {
				var errs []error
				if err := h.OnStop(ctx); err != nil {
					errs = append(errs, fmt.Errorf("tool %s: stop: %w", name, err))
				}
				if c, ok := tool.(interface{ Close() error }); ok {
					if err := c.Close(); err != nil {
						errs = append(errs, fmt.Errorf("tool %s: close: %w", name, err))
					}
				}
				return errors.Join(errs...)
			},
		})
		return
	}

	if c, ok := tool.(interface{ Close() error }); ok {
		lc.Append(fx.Hook{
			OnStop: func(context.Context) error {
				if err := c.Close(); err != nil {
					return fmt.Errorf("tool %s: close: %w", name, err)
				}
				return nil
			},
		})
	}
}

// Run builds and runs an Fx application using the provided logger, options
// and a signal context (SIGINT/SIGTERM).
func Run(logger *zlog.Logger, opts ...fx.Option) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app := fx.New(
		fx.WithLogger(func() fxevent.Logger { return &fxLogger{log: logger} }),
		fx.Provide(func() context.Context { return ctx }),
		fx.Options(opts...),
	)
	if err := app.Err(); err != nil {
		return err
	}

	app.Run()
	return nil
}

// fxLogger routes Fx events into zlog.
type fxLogger struct {
	log *zlog.Logger
}

var _ fxevent.Logger = (*fxLogger)(nil)

func (l *fxLogger) LogEvent(event fxevent.Event) {
	if l == nil || l.log == nil {
		return
	}
	switch e := event.(type) {
	case *fxevent.OnStartExecuted:
		if e.Err != nil {
			l.log.Err(e.Err).Str("callee", e.FunctionName).Msg("OnStart hook failed")
		} else {
			l.log.Debug().Str("callee", e.FunctionName).Msg("OnStart hook executed")
		}
	case *fxevent.OnStopExecuted:
		if e.Err != nil {
			l.log.Err(e.Err).Str("callee", e.FunctionName).Msg("OnStop hook failed")
		} else {
			l.log.Debug().Str("callee", e.FunctionName).Msg("OnStop hook executed")
		}
	case *fxevent.Started:
		if e.Err != nil {
			l.log.Err(e.Err).Msg("start failed")
		} else {
			l.log.Info().Msg("started")
		}
	case *fxevent.Stopping:
		l.log.Info().Str("signal", e.Signal.String()).Msg("received signal, stopping")
	case *fxevent.Stopped:
		if e.Err != nil {
			l.log.Err(e.Err).Msg("stop failed")
		} else {
			l.log.Info().Msg("stopped")
		}
	case *fxevent.RollingBack:
		l.log.Err(e.StartErr).Msg("start failed, rolling back")
	}
}
