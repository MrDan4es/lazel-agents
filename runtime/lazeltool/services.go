package lazeltool

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/adk/v2/session"

	"github.com/mrdan4es/lazel-agents/runtime/runcontext"
)

// RunContext is the per-run context attached by the runtime and readable from
// tool functions.
type RunContext = runcontext.Context

// RequestFromContext returns the trusted run context attached to ctx.
func RequestFromContext(ctx context.Context) (*RunContext, bool) {
	return runcontext.From(ctx)
}

// SetArtifact stores a structured artifact for the current run (for example
// pending proposals to be rendered by a transport). It is a no-op error when no
// run context is present.
func SetArtifact(ctx context.Context, key string, value any) error {
	rc, ok := runcontext.From(ctx)
	if !ok {
		return errors.New("lazeltool: no run context in context")
	}
	return rc.SetArtifact(key, value)
}

// AppendArtifact appends a value to a list artifact for the current run.
func AppendArtifact(ctx context.Context, key string, value any) error {
	rc, ok := runcontext.From(ctx)
	if !ok {
		return errors.New("lazeltool: no run context in context")
	}
	return rc.AppendArtifact(key, value)
}

// ServiceProvider is optionally implemented by runtime deps; plugins use it to
// share services with tools and other plugins.
type ServiceProvider interface {
	ProvideService(name string, svc any) error
}

// ServiceResolver is optionally implemented by runtime deps.
type ServiceResolver interface {
	LookupService(name string) (any, bool)
}

// LifecycleRegistrar is optionally implemented by runtime deps.
type LifecycleRegistrar interface {
	RegisterOnStart(fn func(context.Context) error) error
	RegisterOnStop(fn func(context.Context) error) error
}

// Provide registers a named service in the runtime service registry.
func Provide(deps Deps, name string, svc any) error {
	if deps == nil {
		return errors.New("lazeltool: deps is nil")
	}
	if name == "" {
		return errors.New("lazeltool: service name must not be empty")
	}
	if svc == nil {
		return fmt.Errorf("lazeltool: service %q is nil", name)
	}
	provider, ok := deps.(ServiceProvider)
	if !ok {
		return errors.New("lazeltool: deps does not support service injection")
	}
	if err := provider.ProvideService(name, svc); err != nil {
		return err
	}
	return nil
}

// Resolve retrieves a named service from the runtime service registry.
func Resolve[T any](deps Deps, name string) (T, error) {
	var zero T
	if deps == nil {
		return zero, errors.New("lazeltool: deps is nil")
	}
	resolver, ok := deps.(ServiceResolver)
	if !ok {
		return zero, errors.New("lazeltool: deps does not support service resolution")
	}
	raw, ok := resolver.LookupService(name)
	if !ok {
		return zero, fmt.Errorf("lazeltool: service %q is not provided", name)
	}
	v, ok := raw.(T)
	if !ok {
		return zero, fmt.Errorf("lazeltool: service %q has type %T, want %T", name, raw, zero)
	}
	return v, nil
}

// OnStart registers a lifecycle start hook. Hooks run in registration order.
func OnStart(deps Deps, fn func(context.Context) error) error {
	if deps == nil {
		return errors.New("lazeltool: deps is nil")
	}
	if fn == nil {
		return errors.New("lazeltool: start hook is nil")
	}
	reg, ok := deps.(LifecycleRegistrar)
	if !ok {
		return errors.New("lazeltool: deps does not support lifecycle hooks")
	}
	return reg.RegisterOnStart(fn)
}

// OnStop registers a lifecycle stop hook. Hooks run in reverse order.
func OnStop(deps Deps, fn func(context.Context) error) error {
	if deps == nil {
		return errors.New("lazeltool: deps is nil")
	}
	if fn == nil {
		return errors.New("lazeltool: stop hook is nil")
	}
	reg, ok := deps.(LifecycleRegistrar)
	if !ok {
		return errors.New("lazeltool: deps does not support lifecycle hooks")
	}
	return reg.RegisterOnStop(fn)
}

// SessionServiceName is the service name used for an optional ADK session
// service provided by a plugin.
const SessionServiceName = "lazel.session"

// ProvideSession provides an ADK session.Service for the runtime agent.
func ProvideSession(deps Deps, svc session.Service) error {
	if svc == nil {
		return errors.New("lazeltool: session service is nil")
	}
	return Provide(deps, SessionServiceName, svc)
}

// ResolveSession resolves the ADK session.Service provided by a plugin.
func ResolveSession(deps Deps) (session.Service, error) {
	return Resolve[session.Service](deps, SessionServiceName)
}
