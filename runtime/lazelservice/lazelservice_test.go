package lazelservice

import (
	"context"
	"strings"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type fakeDeps struct {
	services map[string]any
}

func (f *fakeDeps) LoadConfig(string, any) error        { return nil }
func (f *fakeDeps) Logger(context.Context) *zlog.Logger { return zlog.Nop() }
func (f *fakeDeps) AgentName() string                   { return "test" }
func (f *fakeDeps) Namespace() string                   { return "test_ns" }
func (f *fakeDeps) ProvideService(name string, svc any) error {
	if f.services == nil {
		f.services = map[string]any{}
	}
	if _, exists := f.services[name]; exists {
		return nil
	}
	f.services[name] = svc
	return nil
}
func (f *fakeDeps) LookupService(name string) (any, bool) {
	v, ok := f.services[name]
	return v, ok
}

type testService struct{ value string }

func TestTypedServiceKeyProvidesAndResolves(t *testing.T) {
	deps := &fakeDeps{}
	key := NewKey[*testService]("test.service")
	svc := &testService{value: "ok"}
	if err := key.Provide(deps, svc); err != nil {
		t.Fatalf("Provide: %v", err)
	}
	got, err := key.Resolve(deps)
	if err != nil || got != svc {
		t.Fatalf("Resolve = %v, %v", got, err)
	}
}

func TestTypedServiceKeyErrors(t *testing.T) {
	deps := &fakeDeps{}
	key := NewKey[*testService]("test.missing")
	if _, err := key.Resolve(deps); err == nil || !strings.Contains(err.Error(), "not provided") {
		t.Fatalf("missing service error = %v", err)
	}

	deps.services = map[string]any{"test.missing": "wrong-type"}
	if _, err := key.Resolve(deps); err == nil || !strings.Contains(err.Error(), "has type") {
		t.Fatalf("wrong type error = %v", err)
	}
	var _ lazeltool.Deps = (*fakeDeps)(nil)
}
