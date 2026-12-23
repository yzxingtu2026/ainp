package personalization

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
)

func TestProjectConversationEndingKeepsAssistantTailAndSkipsToolParts(t *testing.T) {
	parts := func(items ...aimodelruntime.ContentPart) json.RawMessage {
		raw, err := json.Marshal(items)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	records := []messageProjection{
		{Role: "user", Sequence: 1, Content: parts(aimodelruntime.ContentPart{Type: aimodelruntime.PartInputText, Text: "文章入库那事搞定没"})},
		{Role: "assistant", Sequence: 2, Content: parts(
			aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "我先查一下重复记录。"},
			aimodelruntime.ContentPart{Type: aimodelruntime.PartToolCall, ToolCallID: "t1", ToolName: "demo"},
		)},
		{Role: "assistant", Sequence: 3, Content: parts(
			aimodelruntime.ContentPart{Type: aimodelruntime.PartReasoningText, Text: "内部思考不应外泄"},
			aimodelruntime.ContentPart{Type: aimodelruntime.PartOutputText, Text: "查出 3 篇重复，还没清理。"},
		)},
	}
	got := projectConversationEnding(records, 1600)
	if len(got) != 3 {
		t.Fatalf("expected user + two assistant tails, got %#v", got)
	}
	if got[0].Role != "assistant" || got[0].Text != "查出 3 篇重复，还没清理。" {
		t.Fatalf("newest assistant reply must lead: %#v", got[0])
	}
	if got[1].Text != "我先查一下重复记录。" {
		t.Fatalf("tool-turn narration must keep only its text: %#v", got[1])
	}
	if got[2].Role != "user" || got[2].Text != "文章入库那事搞定没" {
		t.Fatalf("user tone sample must be kept: %#v", got[2])
	}
	for _, message := range got {
		if message.Text == "内部思考不应外泄" {
			t.Fatal("reasoning must not leak into personalization context")
		}
	}
}

func TestValidatePersonalizationAllowsActionBriefLength(t *testing.T) {
	brief := strings.Repeat("查", 400)
	if err := validatePersonalization("杨总，随时为您效劳。", []PersonalizationSuggestion{{Title: "继续入库核查", Prompt: brief, SourceType: "recent_conversation"}}); err != nil {
		t.Fatalf("400-rune action brief must pass: %v", err)
	}
	if err := validatePersonalization("杨总，随时为您效劳。", []PersonalizationSuggestion{{Title: "继续入库核查", Prompt: brief + "查", SourceType: "recent_conversation"}}); err == nil {
		t.Fatal("over-length prompt must fail")
	}
}
