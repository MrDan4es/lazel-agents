// Package lazelservice provides compile-time typed keys for the runtime
// service registry used by plugins and tools.
package lazelservice

import (
	"errors"
	"fmt"

	"google.golang.org/adk/v2/session"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

// Key is a typed service registry key. The service type is checked by the Go
// compiler at both Provide and Resolve call sites.
type Key[T any] struct {
	name string
}

// NewKey creates a service key with a globally unique name (for example
// "niff.graph").
func NewKey[T any](name string) *Key[T] {
	if name == "" {
		panic("lazelservice: service key name must not be empty")
	}
	return &Key[T]{name: name}
}

// Name returns the registry name of the key.
func (k *Key[T]) Name() string {
	if k == nil {
		return ""
	}
	return k.name
}

// Provide registers svc under this key in the runtime service registry.
func (k *Key[T]) Provide(deps lazeltool.Deps, svc T) error {
	if k == nil {
		return errors.New("lazelservice: nil key")
	}
	return lazeltool.Provide(deps, k.name, svc)
}

// Resolve retrieves the service registered under this key. Compile-time
// services are checked by type; missing/wrongly typed services produce a
// descriptive runtime error at startup.
func (k *Key[T]) Resolve(deps lazeltool.Deps) (T, error) {
	var zero T
	if k == nil {
		return zero, errors.New("lazelservice: nil key")
	}
	if deps == nil {
		return zero, errors.New("lazelservice: deps is nil")
	}
	resolver, ok := deps.(lazeltool.ServiceResolver)
	if !ok {
		return zero, errors.New("lazelservice: deps does not support service resolution")
	}
	raw, ok := resolver.LookupService(k.name)
	if !ok {
		return zero, fmt.Errorf("lazelservice: service %q is not provided (want %T)", k.name, zero)
	}
	v, ok := raw.(T)
	if !ok {
		return zero, fmt.Errorf("lazelservice: service %q has type %T, want %T", k.name, raw, zero)
	}
	return v, nil
}

// Session is the built-in key for an optional ADK session.Service provided by
// a plugin. It uses the same name as lazeltool.ProvideSession for compatibility.
var Session = NewKey[session.Service](lazeltool.SessionServiceName)
