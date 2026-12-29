// Package auth provides pluggable authentication for the agent HTTP API.
//
// The default implementation authenticates static Bearer tokens; users can
// supply their own Authenticator to integrate an external identity provider.
// A Principal is attached to the request context so handlers and tools can
// implement authorization policies.
package auth

import (
	"context"
	"errors"
	"net/http"
)

// Anonymous is the source reported when authentication is disabled.
const Anonymous = "anonymous"

// ErrUnauthorized is returned by an Authenticator when credentials are
// missing or invalid.
var ErrUnauthorized = errors.New("unauthorized")

// ErrForbidden is returned by an Authenticator when credentials are valid
// but the principal is not allowed to access the agent.
var ErrForbidden = errors.New("forbidden")

// Principal is the authenticated caller.
type Principal struct {
	// Subject identifies the caller (for example a token name or user id).
	Subject string
	// Source names the authentication method ("bearer", "anonymous", ...).
	Source string
	// Scopes holds optional permissions granted to the caller.
	Scopes []string
	// Claims holds optional additional attributes (never secrets).
	Claims map[string]string
	// Anonymous is true when no authentication was performed.
	Anonymous bool
}

// Authenticator authenticates an incoming HTTP request.
//
// Returning ErrUnauthorized maps to HTTP 401, ErrForbidden maps to HTTP 403.
// Any other error maps to HTTP 500.
type Authenticator interface {
	Authenticate(r *http.Request) (Principal, error)
}

// HeaderAuthenticator is an Authenticator that reads credentials from the
// request (header, cookie, etc.).
type HeaderAuthenticator interface {
	AuthenticateHeader(header http.Header) (Principal, error)
}

// AuthenticatorFunc adapts a function to the Authenticator interface.
type AuthenticatorFunc func(r *http.Request) (Principal, error)

// Authenticate calls f(r).
func (f AuthenticatorFunc) Authenticate(r *http.Request) (Principal, error) {
	return f(r)
}

type contextKey struct{}

// WithPrincipal returns a context carrying the given principal.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

// PrincipalFromContext returns the principal attached to ctx. The boolean is
// false when no principal was set.
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	p, ok := ctx.Value(contextKey{}).(Principal)
	return p, ok
}

// AllowAll authenticates every request anonymously. It is used when
// authentication is disabled.
type AllowAll struct{}

// Authenticate returns an anonymous principal.
func (AllowAll) Authenticate(_ *http.Request) (Principal, error) {
	return Principal{Subject: "anonymous", Source: Anonymous, Anonymous: true}, nil
}
