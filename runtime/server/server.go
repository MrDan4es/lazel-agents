// Package server implements the agent HTTP API: /v1/run, /v1/stream,
// /healthz, /readyz and /metadata, plus plugin-provided routes.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/mrdan4es/lazel-agents/runtime/webui"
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

	// WebUI mounts the embedded browser chat UI on GET /. Static UI assets
	// are public even when API authentication is enabled; API calls made by
	// the UI still go through authentication.
	WebUI bool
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
		onEvent := func(ev agentapi.StreamEvent) {
			switch ev.Type {
			case agentapi.StreamDelta:
				emit("delta", map[string]string{"delta": ev.Delta, "session_id": streamSessionID})
			case agentapi.StreamToolCall:
				if ev.ToolCall == nil {
					return
				}
				emit("tool_call", map[string]any{
					"tool_call_id": ev.ToolCall.ID,
					"name":         ev.ToolCall.Name,
					"args":         ev.ToolCall.Args,
					"session_id":   streamSessionID,
				})
			case agentapi.StreamToolResult:
				if ev.ToolResult == nil {
					return
				}
				emit("tool_result", map[string]any{
					"tool_call_id": ev.ToolResult.ID,
					"name":         ev.ToolResult.Name,
					"result":       ev.ToolResult.Result,
					"is_error":     ev.ToolResult.IsError,
					"session_id":   streamSessionID,
				})
			}
		}

		var result agentapi.Result
		var runErr error
		if eventRunner, ok := runner.(agentapi.EventStreamRunner); ok {
			result, runErr = eventRunner.RunStreamEvents(ctx, apiReq, onEvent)
		} else {
			result, runErr = runner.RunStream(ctx, apiReq, func(delta string) {
				onEvent(agentapi.StreamEvent{Type: agentapi.StreamDelta, Delta: delta})
			})
		}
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

	if store, ok := runner.(agentapi.SessionStore); ok {
		registerSessionRoutes(mux, store, cfg.HTTP.MaxBodyBytes)
	}

	for _, route := range opt.Routes {
		registerPluginRoute(mux, route)
	}
	if opt.WebUI {
		mux.Handle("GET /", webui.Handler())
	}

	handler := http.Handler(mux)
	if authenticator := selectAuthenticator(cfg, opt); authenticator != nil {
		handler = authMiddleware(cfg, authenticator, log, handler, func(r *http.Request) bool {
			return matchesPublicRoute(publicMux, r) || (opt.WebUI && isWebUIAssetPath(r))
		})
	} else {
		handler = anonymousMiddleware(handler)
	}
	return handler
}

func registerSessionRoutes(mux *http.ServeMux, store agentapi.SessionStore, maxBodyBytes int64) {
	mux.HandleFunc("GET /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		sessions, err := store.ListSessions(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if sessions == nil {
			sessions = []agentapi.SessionSummary{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	})

	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if maxBodyBytes > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		summary, err := store.CreateSession(r.Context(), req.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, summary)
	})

	mux.HandleFunc("GET /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		detail, err := store.GetSession(r.Context(), r.PathValue("id"))
		if err != nil {
			if errors.Is(err, agentapi.ErrSessionNotFound) {
				writeError(w, http.StatusNotFound, "session not found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, detail)
	})

	mux.HandleFunc("PATCH /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if maxBodyBytes > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		var req struct {
			Title    *string `json:"title"`
			Archived *bool   `json:"archived"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
			return
		}
		err := store.UpdateSessionMeta(r.Context(), r.PathValue("id"), agentapi.SessionMetaPatch{
			Title:    req.Title,
			Archived: req.Archived,
		})
		if err != nil {
			if errors.Is(err, agentapi.ErrSessionNotFound) {
				writeError(w, http.StatusNotFound, "session not found")
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("DELETE /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := store.DeleteSession(r.Context(), r.PathValue("id")); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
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

// isWebUIAssetPath reports whether r targets the embedded web UI shell or its
// static assets. API endpoints such as /metadata and /v1/* remain protected.
func isWebUIAssetPath(r *http.Request) bool {
	if r == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	switch r.URL.Path {
	case "/", "/index.html", "/favicon.ico", "/favicon.svg":
		return true
	}
	return strings.HasPrefix(r.URL.Path, "/assets/")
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
	webUI      bool
	log        *zlog.Logger
}

// New creates the HTTP server and registers Fx lifecycle hooks.
func New(lc fx.Lifecycle, cfg *config.AgentConfig, log *zlog.Logger, runner Runner, meta Metadata, opts ...Options) *Server {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	s := &Server{
		cfg:   cfg.HTTP,
		webUI: opt.WebUI,
		log:   log,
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
			log.Info().Str("addr", lis.Addr().String()).Msg("http server starting")
			if s.webUI {
				url := webUIURL(lis.Addr())
				log.Info().
					Str("url", url).
					Bool("auth_enabled", cfg.Auth.Enabled).
					Msg("web UI available at " + url)
			}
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

// webUIURL builds the browser URL to open the embedded chat UI from the
// listener address. Wildcard listen addresses (":8080", "0.0.0.0:8080",
// "[::]:8080") are rendered as localhost so the printed link is clickable.
func webUIURL(addr net.Addr) string {
	host, port := "localhost", ""
	if addr != nil {
		host, port, _ = net.SplitHostPort(addr.String())
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	hostPort := net.JoinHostPort(host, port)
	return "http://" + hostPort + "/"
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
