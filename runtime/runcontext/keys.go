package runcontext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync"
)

// Metadata is the wire-compatible string map carried with a run. Typed Key[T]
// values are encoded into it so HTTP/JSON transports keep working unchanged.
type Metadata map[string]string

// NewMetadata creates an empty metadata map.
func NewMetadata() Metadata { return make(Metadata) }

// Codec encodes and decodes a typed metadata value to/from a string.
type Codec[T any] struct {
	kind   string
	encode func(T) (string, error)
	decode func(string) (T, error)
}

// Key is a typed metadata key. Keys should be declared once in a shared Go
// package (for example internal/appctx) and reused by transports and tools.
type Key[T any] struct {
	name  string
	codec Codec[T]
}

var (
	keyTypesMu sync.Mutex
	keyTypes   = map[string]string{}
)

func registerKeyType(kind, name, typ string) {
	if name == "" {
		panic("runcontext: key name must not be empty")
	}
	keyTypesMu.Lock()
	defer keyTypesMu.Unlock()
	id := kind + ":" + name
	if prev, ok := keyTypes[id]; ok && prev != typ {
		panic(fmt.Sprintf("runcontext: %s key %q already registered with type %s, got %s", kind, name, prev, typ))
	}
	keyTypes[id] = typ
}

func typeName[T any]() string {
	var zero T
	t := reflect.TypeOf(zero)
	if t == nil {
		t = reflect.TypeFor[T]()
	}
	if t == nil {
		return "unknown"
	}
	return t.String()
}

// NewKey creates a typed metadata key with a custom codec.
func NewKey[T any](name string, codec Codec[T]) *Key[T] {
	registerKeyType("metadata", name, typeName[T]())
	if codec.encode == nil || codec.decode == nil {
		panic("runcontext: key codec must have encode and decode")
	}
	return &Key[T]{name: name, codec: codec}
}

// StringKey creates a string metadata key.
func StringKey(name string) *Key[string] {
	return NewKey(name, Codec[string]{
		kind:   "string",
		encode: func(v string) (string, error) { return v, nil },
		decode: func(raw string) (string, error) { return raw, nil },
	})
}

// Int64Key creates an int64 metadata key.
func Int64Key(name string) *Key[int64] {
	return NewKey(name, Codec[int64]{
		kind: "int64",
		encode: func(v int64) (string, error) {
			return strconv.FormatInt(v, 10), nil
		},
		decode: func(raw string) (int64, error) {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return 0, fmt.Errorf("invalid int64 %q: %w", raw, err)
			}
			return v, nil
		},
	})
}

// BoolKey creates a bool metadata key.
func BoolKey(name string) *Key[bool] {
	return NewKey(name, Codec[bool]{
		kind: "bool",
		encode: func(v bool) (string, error) {
			return strconv.FormatBool(v), nil
		},
		decode: func(raw string) (bool, error) {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				return false, fmt.Errorf("invalid bool %q: %w", raw, err)
			}
			return v, nil
		},
	})
}

// JSONKey creates a metadata key whose T value is stored as JSON text.
func JSONKey[T any](name string) *Key[T] {
	return NewKey(name, Codec[T]{
		kind: "json",
		encode: func(v T) (string, error) {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
		decode: func(raw string) (T, error) {
			var out T
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				return out, err
			}
			return out, nil
		},
	})
}

// Name returns the key's wire name.
func (k *Key[T]) Name() string { return k.name }

// Set writes the typed value into metadata.
func (k *Key[T]) Set(m *Metadata, value T) error {
	if k == nil {
		return errors.New("runcontext: nil key")
	}
	if m == nil {
		return errors.New("runcontext: nil metadata")
	}
	raw, err := k.codec.encode(value)
	if err != nil {
		return fmt.Errorf("runcontext: encode metadata %q: %w", k.name, err)
	}
	if *m == nil {
		*m = Metadata{}
	}
	(*m)[k.name] = raw
	return nil
}

// SetMap writes the typed value into a raw string map.
func (k *Key[T]) SetMap(m map[string]string, value T) error {
	if m == nil {
		return errors.New("runcontext: nil metadata map")
	}
	raw, err := k.codec.encode(value)
	if err != nil {
		return fmt.Errorf("runcontext: encode metadata %q: %w", k.name, err)
	}
	m[k.name] = raw
	return nil
}

// SetContext writes the typed value into the run context attached to ctx.
func (k *Key[T]) SetContext(ctx context.Context, value T) error {
	rc, ok := From(ctx)
	if !ok {
		return errors.New("runcontext: no run context in context")
	}
	return k.Set(&rc.Metadata, value)
}

// LookupMetadata decodes the value and returns an error when it is missing or invalid.
func (k *Key[T]) LookupMetadata(m Metadata) (T, error) {
	var zero T
	if k == nil {
		return zero, errors.New("runcontext: nil key")
	}
	raw, ok := m[k.name]
	if !ok {
		return zero, fmt.Errorf("runcontext: metadata key %q is missing", k.name)
	}
	v, err := k.codec.decode(raw)
	if err != nil {
		return zero, fmt.Errorf("runcontext: decode metadata %q: %w", k.name, err)
	}
	return v, nil
}

// FromMetadata returns the typed value and whether it was present and valid.
func (k *Key[T]) FromMetadata(m Metadata) (T, bool) {
	v, err := k.LookupMetadata(m)
	if err != nil {
		var zero T
		return zero, false
	}
	return v, true
}

// LookupContext decodes the value from the run context attached to ctx.
func (k *Key[T]) LookupContext(ctx context.Context) (T, error) {
	var zero T
	rc, ok := From(ctx)
	if !ok {
		return zero, errors.New("runcontext: no run context in context")
	}
	return k.LookupMetadata(rc.Metadata)
}

// FromContext returns the typed value from the current run context.
func (k *Key[T]) FromContext(ctx context.Context) (T, bool) {
	rc, ok := From(ctx)
	if !ok {
		var zero T
		return zero, false
	}
	return k.FromMetadata(rc.Metadata)
}

// ArtifactKey is a typed artifact key. Values are JSON-serializable and are
// returned as artifacts through agentapi.Result.
type ArtifactKey[T any] struct {
	name string
}

// NewArtifactKey creates a typed artifact key.
func NewArtifactKey[T any](name string) *ArtifactKey[T] {
	registerKeyType("artifact", name, typeName[T]())
	return &ArtifactKey[T]{name: name}
}

// Name returns the artifact's wire name.
func (k *ArtifactKey[T]) Name() string { return k.name }

// Set stores a typed artifact in the current run context.
func (k *ArtifactKey[T]) Set(ctx context.Context, value T) error {
	if k == nil {
		return errors.New("runcontext: nil artifact key")
	}
	rc, ok := From(ctx)
	if !ok {
		return errors.New("runcontext: no run context in context")
	}
	return rc.SetArtifact(k.name, value)
}

// FromContext decodes the artifact from the current run context.
func (k *ArtifactKey[T]) FromContext(ctx context.Context) (T, bool, error) {
	var zero T
	rc, ok := From(ctx)
	if !ok {
		return zero, false, errors.New("runcontext: no run context in context")
	}
	raw, ok := rc.Artifact(k.name)
	if !ok {
		return zero, false, nil
	}
	v, err := decodeArtifactValue[T](k.name, raw)
	if err != nil {
		return zero, false, err
	}
	return v, true, nil
}

// FromArtifacts decodes the artifact from a result's artifact map.
func (k *ArtifactKey[T]) FromArtifacts(artifacts map[string]any) (T, bool, error) {
	var zero T
	if k == nil {
		return zero, false, errors.New("runcontext: nil artifact key")
	}
	if artifacts == nil {
		return zero, false, nil
	}
	raw, ok := artifacts[k.name]
	if !ok {
		return zero, false, nil
	}
	v, err := decodeArtifactValue[T](k.name, raw)
	if err != nil {
		return zero, false, err
	}
	return v, true, nil
}

// AppendArtifact appends a typed element to a slice artifact key.
func AppendArtifact[T any](ctx context.Context, key *ArtifactKey[[]T], value T) error {
	if key == nil {
		return errors.New("runcontext: nil artifact key")
	}
	existing, ok, err := key.FromContext(ctx)
	if err != nil {
		return err
	}
	if !ok {
		existing = []T{}
	}
	existing = append(existing, value)
	return key.Set(ctx, existing)
}

func decodeArtifactValue[T any](name string, raw any) (T, error) {
	var out T
	if typed, ok := raw.(T); ok {
		return typed, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return out, fmt.Errorf("runcontext: encode artifact %q: %w", name, err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		var zero T
		return zero, fmt.Errorf("runcontext: decode artifact %q: %w", name, err)
	}
	return out, nil
}
