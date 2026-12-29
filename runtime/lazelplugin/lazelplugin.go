// Package lazelplugin defines the optional plugin SPI: shared services,
// lifecycle hooks and additional HTTP routes.
package lazelplugin

import (
	"context"
	"net/http"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

// Deps is passed to a plugin factory. LoadConfig reads plugins.<name>.
type Deps interface {
	lazeltool.Deps
	Metadata() agentapi.Metadata
}

// Plugin is implemented by plugin libraries (func LazelPlugin(deps Deps) (Plugin, error)).
// Routes is called once after the runner is built; handlers may use the runner.
type Plugin interface {
	Name() string
	Routes(runner agentapi.Runner) []Route
}

// Route is an additional HTTP route registered on the agent server.
type Route struct {
	Method  string // GET, POST, PUT, DELETE, PATCH, HEAD, OPTIONS; empty matches any.
	Pattern string // Go 1.22+ ServeMux path pattern, e.g. "/api/items/{id}".
	Handler http.Handler
	// Public bypasses authentication and attaches an anonymous principal.
	Public bool
}

// StartHook is optionally implemented by plugins.
type StartHook interface {
	OnStart(context.Context) error
}

// StopHook is optionally implemented by plugins.
type StopHook interface {
	OnStop(context.Context) error
}

// Closer is optionally implemented by plugins; closed after OnStop.
type Closer interface {
	Close() error
}
