package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
)

// BearerAuthenticator validates "Authorization: Bearer <token>" against a
// static list of tokens. Tokens are compared in constant time.
type BearerAuthenticator struct {
	tokens [][]byte
	// Names optionally maps a token to a subject (for logs/audit). Tokens
	// without a name use "bearer".
	names map[string]string
}

// NewBearerAuthenticator creates a BearerAuthenticator for the given tokens.
// Empty tokens are ignored.
func NewBearerAuthenticator(tokens []string) *BearerAuthenticator {
	a := &BearerAuthenticator{names: map[string]string{}}
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		a.tokens = append(a.tokens, []byte(token))
	}
	return a
}

// WithNames optionally associates tokens with subject names. The map key is
// the token value (secret); values appear in Principal.Subject.
func (a *BearerAuthenticator) WithNames(names map[string]string) *BearerAuthenticator {
	if a.names == nil {
		a.names = map[string]string{}
	}
	for token, name := range names {
		if token != "" && name != "" {
			a.names[token] = name
		}
	}
	return a
}

// Authenticate implements Authenticator.
func (a *BearerAuthenticator) Authenticate(r *http.Request) (Principal, error) {
	if a == nil || len(a.tokens) == 0 {
		return Principal{}, ErrUnauthorized
	}
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "bearer "
	if len(value) < len(prefix) || !strings.EqualFold(value[:len(prefix)], prefix) {
		return Principal{}, ErrUnauthorized
	}
	token := strings.TrimSpace(value[len(prefix):])
	if token == "" {
		return Principal{}, ErrUnauthorized
	}

	// Hash both sides so comparisons do not depend on token length.
	got := sha256.Sum256([]byte(token))
	matched := false
	for _, candidate := range a.tokens {
		want := sha256.Sum256(candidate)
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			matched = true
			break
		}
	}
	if !matched {
		return Principal{}, ErrUnauthorized
	}

	subject := "bearer"
	if name, ok := a.names[token]; ok && name != "" {
		subject = name
	}
	return Principal{Subject: subject, Source: "bearer"}, nil
}
