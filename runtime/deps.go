package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type runtimeState struct {
	mu       sync.Mutex
	services map[string]any
	starts   []func(context.Context) error
	stops    []func(context.Context) error
	metadata agentapi.Metadata
}

func newRuntimeState(meta agentapi.Metadata) *runtimeState {
	return &runtimeState{
		services: map[string]any{},
		metadata: meta,
	}
}

func (s *runtimeState) ProvideService(name string, svc any) error {
	if name == "" {
		return errors.New("runtime: service name must not be empty")
	}
	if svc == nil {
		return fmt.Errorf("runtime: service %q is nil", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.services == nil {
		s.services = map[string]any{}
	}
	if _, exists := s.services[name]; exists {
		return fmt.Errorf("runtime: service %q is already provided", name)
	}
	s.services[name] = svc
	return nil
}

func (s *runtimeState) LookupService(name string) (any, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	svc, ok := s.services[name]
	return svc, ok
}

func (s *runtimeState) RegisterOnStart(fn func(context.Context) error) error {
	if fn == nil {
		return errors.New("runtime: start hook is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts = append(s.starts, fn)
	return nil
}

func (s *runtimeState) RegisterOnStop(fn func(context.Context) error) error {
	if fn == nil {
		return errors.New("runtime: stop hook is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stops = append(s.stops, fn)
	return nil
}

func (s *runtimeState) start(ctx context.Context) error {
	s.mu.Lock()
	hooks := append([]func(context.Context) error(nil), s.starts...)
	s.mu.Unlock()
	for i, fn := range hooks {
		if err := fn(ctx); err != nil {
			return fmt.Errorf("runtime: start hook %d: %w", i, err)
		}
	}
	return nil
}

func (s *runtimeState) stop(ctx context.Context) error {
	s.mu.Lock()
	hooks := append([]func(context.Context) error(nil), s.stops...)
	s.mu.Unlock()
	var errs []error
	for i := len(hooks) - 1; i >= 0; i-- {
		if err := hooks[i](ctx); err != nil {
			errs = append(errs, fmt.Errorf("runtime: stop hook %d: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// runtimeDeps implements lazeltool.Deps and the optional service/lifecycle
// interfaces used by plugins and tools. scope selects tools.<key> vs
// plugins.<key> for LoadConfig.
type runtimeDeps struct {
	state     *runtimeState
	agentName string
	cfg       *config.AgentConfig
	scope     string
	namespace string
}

func newRuntimeDeps(state *runtimeState, cfg *config.AgentConfig, agentName, scope string) *runtimeDeps {
	return &runtimeDeps{state: state, cfg: cfg, agentName: agentName, scope: scope}
}

func (d *runtimeDeps) withNamespace(name string) *runtimeDeps {
	clone := *d
	clone.namespace = name
	return &clone
}

func (d *runtimeDeps) LoadConfig(key string, out any) error {
	if d.scope == "plugins" {
		return d.cfg.LoadPlugin(key, out)
	}
	return d.cfg.LoadTool(key, out)
}

func (d *runtimeDeps) Logger(ctx context.Context) *zlog.Logger {
	return zlog.FromContext(ctx)
}

func (d *runtimeDeps) AgentName() string { return d.agentName }

func (d *runtimeDeps) Namespace() string { return d.namespace }

func (d *runtimeDeps) Metadata() agentapi.Metadata {
	if d.state == nil {
		return agentapi.Metadata{}
	}
	return d.state.metadata
}

func (d *runtimeDeps) ProvideService(name string, svc any) error {
	return d.state.ProvideService(name, svc)
}

func (d *runtimeDeps) LookupService(name string) (any, bool) {
	return d.state.LookupService(name)
}

func (d *runtimeDeps) RegisterOnStart(fn func(context.Context) error) error {
	return d.state.RegisterOnStart(fn)
}

func (d *runtimeDeps) RegisterOnStop(fn func(context.Context) error) error {
	return d.state.RegisterOnStop(fn)
}

var (
	_ lazeltool.Deps               = (*runtimeDeps)(nil)
	_ lazeltool.ServiceProvider    = (*runtimeDeps)(nil)
	_ lazeltool.ServiceResolver    = (*runtimeDeps)(nil)
	_ lazeltool.LifecycleRegistrar = (*runtimeDeps)(nil)
)

// multiCloser collects io.Closer values (tools that implement Close() error)
// so they are closed on shutdown.
type multiCloser struct {
	mu      sync.Mutex
	closers []func() error
}

func (m *multiCloser) add(fn func() error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closers = append(m.closers, fn)
}

func (m *multiCloser) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var first error
	// Close in reverse registration order.
	for i := len(m.closers) - 1; i >= 0; i-- {
		if err := m.closers[i](); err != nil && first == nil {
			first = err
		}
	}
	return first
}
