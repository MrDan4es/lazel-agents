package runcontext

import (
	"context"
	"testing"

	"github.com/mrdan4es/lazel-agents/runtime/auth"
)

func TestContextArtifactsAndMetadata(t *testing.T) {
	meta := map[string]string{"chat_id": "42"}
	rc := New("r_1", "s_1", auth.Principal{Subject: "alice"}, meta)
	meta["mutated"] = "yes"

	ctx := With(context.Background(), rc)
	got, ok := From(ctx)
	if !ok || got != rc {
		t.Fatal("run context not restored from context")
	}
	if v, ok := got.MetadataValue("chat_id"); !ok || v != "42" {
		t.Fatalf("metadata chat_id = %q, %v", v, ok)
	}
	if _, ok := got.MetadataValue("mutated"); ok {
		t.Fatal("New must copy metadata")
	}

	if err := got.AppendArtifact("proposals", map[string]string{"id": "p1"}); err != nil {
		t.Fatalf("AppendArtifact: %v", err)
	}
	if err := got.AppendArtifact("proposals", map[string]string{"id": "p2"}); err != nil {
		t.Fatalf("AppendArtifact: %v", err)
	}
	list, ok := got.Artifacts()["proposals"].([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("proposals = %#v", got.Artifacts()["proposals"])
	}
}

func TestTypedKeysAndArtifacts(t *testing.T) {
	chatID := Int64Key("test.typed.chat_id")
	chatType := StringKey("test.typed.chat_type")
	memoryDisabled := BoolKey("test.typed.memory_disabled")
	payload := JSONKey[map[string]string]("test.typed.payload")
	proposals := NewArtifactKey[[]map[string]string]("test.typed.proposals")

	meta := NewMetadata()
	if err := chatID.Set(&meta, 42); err != nil {
		t.Fatalf("chatID.Set: %v", err)
	}
	if err := chatType.Set(&meta, "private"); err != nil {
		t.Fatalf("chatType.Set: %v", err)
	}
	if err := memoryDisabled.Set(&meta, true); err != nil {
		t.Fatalf("memoryDisabled.Set: %v", err)
	}
	if err := payload.Set(&meta, map[string]string{"k": "v"}); err != nil {
		t.Fatalf("payload.Set: %v", err)
	}
	if got := meta["test.typed.chat_id"]; got != "42" {
		t.Fatalf("wire chat_id = %q", got)
	}
	if v, err := chatID.LookupMetadata(meta); err != nil || v != 42 {
		t.Fatalf("chatID = %d, %v", v, err)
	}
	if v, ok := chatType.FromMetadata(meta); !ok || v != "private" {
		t.Fatalf("chatType = %q, %v", v, ok)
	}
	if v, ok := memoryDisabled.FromMetadata(meta); !ok || !v {
		t.Fatalf("memoryDisabled = %v, %v", v, ok)
	}
	if v, ok := payload.FromMetadata(meta); !ok || v["k"] != "v" {
		t.Fatalf("payload = %#v, %v", v, ok)
	}

	rc := New("r_typed", "s", auth.Principal{}, meta)
	ctx := With(context.Background(), rc)
	if err := proposals.Set(ctx, []map[string]string{{"id": "p1"}}); err != nil {
		t.Fatalf("proposals.Set: %v", err)
	}
	if err := AppendArtifact(ctx, proposals, map[string]string{"id": "p2"}); err != nil {
		t.Fatalf("AppendArtifact: %v", err)
	}
	got, ok, err := proposals.FromContext(ctx)
	if err != nil || !ok || len(got) != 2 {
		t.Fatalf("proposals = %#v ok=%v err=%v", got, ok, err)
	}
	if v, ok, err := proposals.FromArtifacts(rc.Artifacts()); err != nil || !ok || len(v) != 2 {
		t.Fatalf("FromArtifacts = %#v ok=%v err=%v", v, ok, err)
	}
	if _, ok := chatID.FromContext(ctx); !ok {
		t.Fatal("typed metadata missing from run context")
	}
	if got, err := chatID.LookupContext(ctx); err != nil || got != 42 {
		t.Fatalf("LookupContext = %d, %v", got, err)
	}
}

func TestArtifactValidation(t *testing.T) {
	rc := New("r_1", "s_1", auth.Principal{}, nil)
	if err := rc.SetArtifact("", "x"); err == nil {
		t.Fatal("expected error for empty key")
	}
	if err := rc.SetArtifact("x", make(chan int)); err == nil {
		t.Fatal("expected error for non-JSON value")
	}
	if err := rc.SetArtifact("x", "scalar"); err != nil {
		t.Fatalf("SetArtifact: %v", err)
	}
	if err := rc.AppendArtifact("x", "again"); err == nil {
		t.Fatal("expected error appending to non-list artifact")
	}
}
