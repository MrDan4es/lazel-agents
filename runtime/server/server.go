// Package server implements the agent HTTP API: /v1/run, /v1/stream,
// /healthz, /readyz and /metadata, plus plugin-provided routes.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"go.uber.org/fx"

	"github.com/mrdan4es/lazel-agents/runtime/agentapi"
	"github.com/mrdan4es/lazel-agents/runtime/auth"
	"github.com/mrdan4es/lazel-agents/runtime/config"
	"github.com/mrdan4es/lazel-agents/runtime/lazelplugin"
	"github.com/mrdan4es/lazel-agents/runtime/runcontext"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

// RunRequest is the POST /v1/run and POST /v1/stream payload.
type RunRequest struct {
	Input     string              `json:"input"`
	SessionID string              `json:"session_id,omitempty"`
	Metadata  runcontext.Metadata `json:"metadata,omitempty"`
}

// RunResponse is the POST /v1/run response.
type RunResponse struct {
	SessionID string         `json:"session_id"`
	Output    string         `json:"output"`
	Artifacts map[string]any `json:"artifacts,omitempty"`
}

// Runner executes one agent turn.
type Runner = agentapi.Runner

// Metadata is the /metadata response body.
type Metadata = agentapi.Metadata

// Options configures optional HTTP server dependencies.
type Options struct {
	// Authenticator overrides the default Bearer authenticator built from
	// cfg.Auth. When nil and cfg.Auth.Enabled is true, configured tokens are
	// used (fail-closed if none are configured).
	Authenticator auth.Authenticator

	// Routes are additional plugin-provided HTTP routes mounted on the same
	// server and covered by the same authentication middleware unless Public.
	Routes []lazelplugin.Route
}

// NewHandler builds the HTTP handler for the agent API. Authentication is
// disabled unless cfg.Auth.Enabled is true; pass Options for a custom
// authenticator.
func NewHandler(cfg *config.AgentConfig, runner Runner, meta Metadata, opts ...Options) http.Handler {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	return newHandler(cfg, runner, meta, opt, zlog.Nop())
}

func newHandler(cfg *config.AgentConfig, runner Runner, meta Metadata, opt Options, log *zlog.Logger) http.Handler {
	mux := http.NewServeMux()
	publicMux := newPublicRouteMux(opt.Routes)

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	mux.HandleFunc("GET /metadata", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, meta)
	})
	mux.HandleFunc("POST /v1/run", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeRunRequest(w, r, cfg.HTTP.MaxBodyBytes)
		if !ok {
			return
		}
		ctx, cancel := requestContext(r.Context(), cfg.Limits.RequestTimeout)
		defer cancel()

		apiReq := agentapi.Request{
			Input:     req.Input,
			SessionID: req.SessionID,
			Principal: principalForRequest(r),
			Metadata:  req.Metadata,
		}
		result, err := runner.Run(ctx, apiReq)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, RunResponse{
			SessionID: result.SessionID,
			Output:    result.Output,
			Artifacts: result.Artifacts,
		})
	})
	mux.HandleFunc("POST /v1/stream", func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeRunRequest(w, r, cfg.HTTP.MaxBodyBytes)
		if !ok {
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeError(w, http.StatusInternalServerError, "streaming unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)

		emit := func(event string, payload any) {
			b, err := json.Marshal(payload)
			if err != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
			flusher.Flush()
		}

		ctx, cancel := requestContext(r.Context(), cfg.Limits.RequestTimeout)
		defer cancel()

		apiReq := agentapi.Request{
			Input:     req.Input,
			SessionID: req.SessionID,
			Principal: principalForRequest(r),
			Metadata:  req.Metadata,
		}
		streamSessionID := req.SessionID
		result, runErr := runner.RunStream(ctx, apiReq, func(delta string) {
			emit("delta", map[string]string{"delta": delta, "session_id": streamSessionID})
		})
		if runErr != nil {
			emit("error", map[string]string{"error": runErr.Error()})
			return
		}
		donePayload := map[string]any{"session_id": result.SessionID}
		if len(result.Artifacts) > 0 {
			donePayload["artifacts"] = result.Artifacts
		}
		emit("done", donePayload)
	})

	for _, route := range opt.Routes {
		registerPluginRoute(mux, route)
	}

	handler := http.Handler(mux)
	if authenticator := selectAuthenticator(cfg, opt); authenticator != nil {
		handler = authMiddleware(cfg, authenticator, log, handler, func(r *http.Request) bool {
			return matchesPublicRoute(publicMux, r)
		})
	} else {
		handler = anonymousMiddleware(handler)
	}
	return handler
}

func registerPluginRoute(mux *http.ServeMux, route lazelplugin.Route) {
	pattern := routePattern(route)
	if pattern == "" {
		panic("server: plugin route pattern must not be empty")
	}
	if route.Handler == nil {
		panic("server: plugin route " + pattern + " has nil handler")
	}
	mux.Handle(pattern, route.Handler)
}

func routePattern(route lazelplugin.Route) string {
	pattern := strings.TrimSpace(route.Pattern)
	if pattern == "" {
		return ""
	}
	method := strings.ToUpper(strings.TrimSpace(route.Method))
	if method != "" && !strings.Contains(pattern, " ") {
		return method + " " + pattern
	}
	return pattern
}

func newPublicRouteMux(routes []lazelplugin.Route) *http.ServeMux {
	mux := http.NewServeMux()
	for _, route := range routes {
		if !route.Public {
			continue
		}
		pattern := routePattern(route)
		if pattern == "" {
			continue
		}
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}

func matchesPublicRoute(publicMux *http.ServeMux, r *http.Request) bool {
	if publicMux == nil || r == nil {
		return false
	}
	_, pattern := publicMux.Handler(r)
	return pattern != ""
}

func principalForRequest(r *http.Request) auth.Principal {
	if r != nil {
		if p, ok := auth.PrincipalFromContext(r.Context()); ok {
			return p
		}
	}
	return auth.Principal{Subject: "anonymous", Source: auth.Anonymous, Anonymous: true}
}

func anonymousMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.PrincipalFromContext(r.Context()); !ok {
			p := auth.Principal{Subject: "anonymous", Source: auth.Anonymous, Anonymous: true}
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

func selectAuthenticator(cfg *config.AgentConfig, opt Options) auth.Authenticator {
	if opt.Authenticator != nil {
		return opt.Authenticator
	}
	if cfg == nil || !cfg.Auth.Enabled {
		return nil
	}
	tokens := append([]string(nil), cfg.Auth.Tokens...)
	if cfg.Auth.TokensFile != "" {
		data, err := os.ReadFile(cfg.Auth.TokensFile)
		if err != nil {
			// Fail closed: an unreadable token file must not open the API.
			return auth.NewBearerAuthenticator(nil)
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			tokens = append(tokens, line)
		}
	}
	// Note: tokens == nil is intentional here; an enabled API with no
	// credentials rejects every request (fail-closed).
	return auth.NewBearerAuthenticator(tokens)
}

func isPublicPath(cfg *config.AgentConfig, path string) bool {
	if cfg == nil {
		return false
	}
	for _, public := range cfg.Auth.PublicPaths {
		if public == path {
			return true
		}
	}
	return false
}

func authMiddleware(cfg *config.AgentConfig, authenticator auth.Authenticator, log *zlog.Logger, next http.Handler, publicRoute func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(cfg, r.URL.Path) || (publicRoute != nil && publicRoute(r)) {
			p := auth.Principal{Subject: "anonymous", Source: auth.Anonymous, Anonymous: true}
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
			return
		}
		principal, err := authenticator.Authenticate(r)
		if err != nil {
			reason := "auth_error"
			status := http.StatusInternalServerError
			switch {
			case errors.Is(err, auth.ErrUnauthorized):
				reason = "unauthorized"
				status = http.StatusUnauthorized
				w.Header().Set("WWW-Authenticate", "Bearer")
			case errors.Is(err, auth.ErrForbidden):
				reason = "forbidden"
				status = http.StatusForbidden
			}
			if log != nil && cfg != nil && cfg.Auth.AuditPrincipal {
				log.Warn().Str("reason", reason).Str("path", r.URL.Path).Msg("authentication failed")
			}
			if status == http.StatusInternalServerError {
				writeError(w, status, "authentication failed")
				return
			}
			writeError(w, status, reason)
			return
		}
		if cfg != nil && cfg.Auth.RejectAnon && principal.Anonymous {
			if log != nil && cfg.Auth.AuditPrincipal {
				log.Warn().Str("reason", "anonymous").Str("path", r.URL.Path).Msg("authentication failed")
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if log != nil && cfg != nil && cfg.Auth.AuditPrincipal {
			log.Debug().Str("principal", principal.Subject).Str("source", principal.Source).Str("path", r.URL.Path).Msg("authenticated request")
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
	})
}

// Server is the agent HTTP server.
type Server struct {
	httpServer *http.Server
	cfg        config.HTTPConfig
	log        *zlog.Logger
}

// New creates the HTTP server and registers Fx lifecycle hooks.
func New(lc fx.Lifecycle, cfg *config.AgentConfig, log *zlog.Logger, runner Runner, meta Metadata, opts ...Options) *Server {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	s := &Server{
		cfg: cfg.HTTP,
		log: log,
		httpServer: &http.Server{
			Addr:              cfg.HTTP.ListenAddr,
			Handler:           newHandler(cfg, runner, meta, opt, log),
			ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
			ReadTimeout:       cfg.HTTP.ReadTimeout,
			WriteTimeout:      cfg.HTTP.WriteTimeout,
			IdleTimeout:       cfg.HTTP.IdleTimeout,
		},
	}

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			lis, err := net.Listen("tcp", s.cfg.ListenAddr)
			if err != nil {
				return fmt.Errorf("listen %s: %w", s.cfg.ListenAddr, err)
			}
			log.Info().Str("addr", s.cfg.ListenAddr).Msg("http server starting")
			go func() {
				if err := s.httpServer.Serve(lis); err != nil && !errors.Is(err, http.ErrServerClosed) {
					log.Err(err).Msg("http server stopped unexpectedly")
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			timeout := cfg.Shutdown.Timeout
			if timeout <= 0 {
				timeout = 10 * time.Second
			}
			stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
			defer cancel()
			return s.httpServer.Shutdown(stopCtx)
		},
	})

	return s
}

func decodeRunRequest(w http.ResponseWriter, r *http.Request, maxBodyBytes int64) (RunRequest, bool) {
	if maxBodyBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	}
	var req RunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return req, false
	}
	if strings.TrimSpace(req.Input) == "" {
		writeError(w, http.StatusBadRequest, "input must not be empty")
		return req, false
	}
	return req, true
}

func requestContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(parent, timeout)
	}
	return context.WithCancel(parent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
