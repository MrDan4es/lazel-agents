package runtime

import (
	"context"
	"sync"

	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// toolDeps implements lazeltool.Deps on top of the runtime AgentConfig.
type toolDeps struct {
	agentName string
	cfg       *config.AgentConfig
}

func (d *toolDeps) LoadConfig(key string, out any) error {
	return d.cfg.LoadTool(key, out)
}

func (d *toolDeps) Logger(ctx context.Context) *zlog.Logger {
	return zlog.FromContext(ctx)
}

func (d *toolDeps) AgentName() string { return d.agentName }

var _ lazeltool.Deps = (*toolDeps)(nil)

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
