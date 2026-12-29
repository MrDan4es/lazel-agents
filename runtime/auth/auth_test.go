package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPrincipalContext(t *testing.T) {
	ctx := context.Background()
	if _, ok := PrincipalFromContext(ctx); ok {
		t.Fatal("expected no principal")
	}
	p := Principal{Subject: "alice", Source: "bearer"}
	got, ok := PrincipalFromContext(WithPrincipal(ctx, p))
	if !ok || got.Subject != "alice" || got.Source != "bearer" {
		t.Fatalf("principal = %+v, ok=%v", got, ok)
	}
}

func TestAllowAll(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	p, err := (AllowAll{}).Authenticate(req)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if !p.Anonymous || p.Source != Anonymous {
		t.Fatalf("principal = %+v", p)
	}
}

func TestBearerAuthenticator(t *testing.T) {
	a := NewBearerAuthenticator([]string{"", "token-1", " token-2 "}).WithNames(map[string]string{"token-1": "alice"})

	cases := []struct {
		name   string
		header string
		ok     bool
		sub    string
	}{
		{name: "missing", header: "", ok: false},
		{name: "wrong scheme", header: "Basic abc", ok: false},
		{name: "empty token", header: "Bearer   ", ok: false},
		{name: "wrong token", header: "Bearer nope", ok: false},
		{name: "valid named", header: "Bearer token-1", ok: true, sub: "alice"},
		{name: "valid default subject", header: "bearer token-2", ok: true, sub: "bearer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/run", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			p, err := a.Authenticate(req)
			if tc.ok {
				if err != nil {
					t.Fatalf("Authenticate: %v", err)
				}
				if p.Subject != tc.sub || p.Source != "bearer" {
					t.Fatalf("principal = %+v, want subject %q", p, tc.sub)
				}
				return
			}
			if !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("err = %v, want ErrUnauthorized", err)
			}
		})
	}
}

func TestBearerAuthenticatorNoTokens(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1/run", nil)
	req.Header.Set("Authorization", "Bearer anything")
	if _, err := NewBearerAuthenticator(nil).Authenticate(req); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
}
