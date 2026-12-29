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
