package lifecycle

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/fx"
)

type testComponent struct {
	name     string
	events   *[]string
	startErr error
	stopErr  error
	closed   *bool
}

func (c *testComponent) OnStart(context.Context) error {
	*c.events = append(*c.events, "start:"+c.name)
	return c.startErr
}

func (c *testComponent) OnStop(context.Context) error {
	*c.events = append(*c.events, "stop:"+c.name)
	return c.stopErr
}

func (c *testComponent) Close() error {
	*c.closed = true
	*c.events = append(*c.events, "close:"+c.name)
	return nil
}

type closerOnly struct {
	events *[]string
}

func (c *closerOnly) Close() error {
	*c.events = append(*c.events, "close-only")
	return nil
}

func newTestApp(tools map[string]any, order []string) fx.Option {
	return fx.Invoke(func(lc fx.Lifecycle) {
		for _, name := range order {
			RegisterTool(lc, name, tools[name])
		}
	})
}

func TestRegisterToolOrderAndCloser(t *testing.T) {
	var events []string
	closed := false

	a := &testComponent{name: "a", events: &events, closed: &closed}
	b := &testComponent{name: "b", events: &events, closed: &closed}

	app := fx.New(
		fx.NopLogger,
		newTestApp(map[string]any{"a": a, "b": b}, []string{"a", "b"}),
	)
	if err := app.Err(); err != nil {
		t.Fatalf("fx app error: %v", err)
	}
	ctx := context.Background()
	if err := app.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := app.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}

	want := []string{"start:a", "start:b", "stop:b", "close:b", "stop:a", "close:a"}
	if len(events) != len(want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events[%d] = %q, want %q (all: %v)", i, events[i], want[i], events)
		}
	}
	if !closed {
		t.Fatal("expected Close to be called")
	}
}

func TestStartErrorRollsBack(t *testing.T) {
	var events []string
	closed := false

	a := &testComponent{name: "a", events: &events, closed: &closed}
	b := &testComponent{name: "b", events: &events, closed: &closed, startErr: errors.New("boom")}

	app := fx.New(
		fx.NopLogger,
		newTestApp(map[string]any{"a": a, "b": b}, []string{"a", "b"}),
	)
	if err := app.Err(); err != nil {
		t.Fatalf("fx app error: %v", err)
	}
	if err := app.Start(context.Background()); err == nil {
		t.Fatal("expected start error")
	}
	_ = app.Stop(context.Background())

	foundStopA := false
	for _, e := range events {
		if e == "stop:a" || e == "close:a" {
			foundStopA = true
		}
	}
	if !foundStopA {
		t.Fatalf("expected rollback of a, got events: %v", events)
	}
}

func TestStopErrorDoesNotPreventOtherStops(t *testing.T) {
	var events []string
	closed := false

	a := &testComponent{name: "a", events: &events, closed: &closed}
	b := &testComponent{name: "b", events: &events, closed: &closed, stopErr: errors.New("stop boom")}

	app := fx.New(
		fx.NopLogger,
		newTestApp(map[string]any{"a": a, "b": b}, []string{"a", "b"}),
	)
	if err := app.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	err := app.Stop(context.Background())
	if err == nil {
		t.Fatal("expected stop error")
	}
	foundStopA := false
	for _, e := range events {
		if e == "stop:a" {
			foundStopA = true
		}
	}
	if !foundStopA {
		t.Fatalf("expected stop:a despite stop:b error, events: %v", events)
	}
}

func TestCloserOnly(t *testing.T) {
	var events []string
	app := fx.New(
		fx.NopLogger,
		newTestApp(map[string]any{"c": &closerOnly{events: &events}}, []string{"c"}),
	)
	if err := app.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := app.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(events) != 1 || events[0] != "close-only" {
		t.Fatalf("events = %v", events)
	}
}
