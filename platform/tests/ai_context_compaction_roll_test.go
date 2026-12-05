package tests

import (
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aiconversation"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func TestRollingCompactionKeepsParentTailAndNewMessages(t *testing.T) {
	message := func(id string, sequence uint64) aiconversation.Message {
		return aiconversation.Message{ID: id, Sequence: sequence, Role: aimodelruntime.RoleUser,
			Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: id}}}
	}
	full := aiconversation.AssemblyResult{Messages: []aiconversation.Message{
		message("old-1", 1), message("old-2", 2), message("tail-3", 3), message("tail-4", 4), message("new-5", 5),
	}, SourceSequenceFrom: 1, SourceSequenceTo: 5}
	parent := aiconversation.SnapshotPayload{Summary: &aiconversation.CompactionSummary{Goal: "remember old facts"},
		RetainedMessages: []aiconversation.Message{message("tail-3", 3), message("tail-4", 4)}}
	rolled, ok := aiconversation.RollForwardAssembly(full, parent, "snapshot-1")
	if !ok || len(rolled.Messages) != 4 {
		t.Fatalf("rolling failed: ok=%v messages=%d", ok, len(rolled.Messages))
	}
	if rolled.Messages[0].ID != "snapshot-1:summary" || !strings.Contains(rolled.Messages[0].Content[0].Text, "remember old facts") {
		t.Fatalf("parent summary missing: %+v", rolled.Messages[0])
	}
	for i, expected := range []string{"tail-3", "tail-4", "new-5"} {
		if rolled.Messages[i+1].ID != expected {
			t.Fatalf("message %d = %s, want %s", i+1, rolled.Messages[i+1].ID, expected)
		}
	}
	if len(full.Messages) != 5 || full.Messages[0].ID != "old-1" || rolled.SourceSequenceFrom != 1 || rolled.SourceSequenceTo != 5 {
		t.Fatal("canonical assembly or source range was changed")
	}
}
