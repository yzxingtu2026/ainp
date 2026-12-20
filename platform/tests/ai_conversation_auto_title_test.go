package tests

import (
	"encoding/json"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
)

func TestConversationAutoTitleValidationAndSourceBounds(t *testing.T) {
	if !conversation.ValidGeneratedTitle("采购申请流程") {
		t.Fatal("valid short title was rejected")
	}
	for _, title := range []string{"", "标题超过限制标题超过限制标题超过限制标题超过限制", "标题\n污染"} {
		if conversation.ValidGeneratedTitle(title) {
			t.Fatalf("invalid title accepted: %q", title)
		}
	}
	content, err := json.Marshal([]aimodelruntime.ContentPart{
		{Type: aimodelruntime.PartInputText, Text: "第一条问题"},
		{Type: aimodelruntime.PartInputFile, Text: "不得作为正文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := conversation.TitleSourceText(content, aimodelruntime.PartInputText); got != "第一条问题" {
		t.Fatalf("first question source = %q", got)
	}
}
