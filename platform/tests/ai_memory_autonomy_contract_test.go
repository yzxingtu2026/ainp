package tests

import (
	"errors"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
)

func TestAIMemoryVirtualPathContract(t *testing.T) {
	for _, path := range []string{"MEMORY.md", "topics/preference.md", "project/a/b.md"} {
		if err := aimemory.ValidatePath(path); err != nil {
			t.Errorf("valid path %q: %v", path, err)
		}
	}
	for _, path := range []string{"", ".", "..", "../MEMORY.md", "topics/../../secret.md", "/etc/passwd.md", "topics//note.md", "topics/./note.md", "topics\\note.md", "topic.txt", "topic.md\x00secret", " topic.md"} {
		if err := aimemory.ValidatePath(path); !errors.Is(err, aimemory.ErrInvalidMemory) {
			t.Errorf("unsafe path %q accepted: %v", path, err)
		}
	}
	if err := aimemory.ValidateTopicPath("MEMORY.md"); !errors.Is(err, aimemory.ErrInvalidMemory) {
		t.Fatalf("writable index accepted: %v", err)
	}
	if err := (aimemory.TopicWriteRequest{Path: "topics/a.md", Name: "A", Content: "body", IdempotencyKey: "run-1"}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (aimemory.EditRequest{Path: "topics/a.md", OldString: "body", NewString: "new", ExpectedRevision: 1, IdempotencyKey: "edit-1"}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []aimemory.TopicWriteRequest{{Path: "MEMORY.md", Name: "A", Content: "body", IdempotencyKey: "run-1"}, {Path: "topics/a.md", Name: "A", Content: "body"}} {
		if err := invalid.Validate(); !errors.Is(err, aimemory.ErrInvalidMemory) {
			t.Errorf("invalid topic write accepted: %#v: %v", invalid, err)
		}
	}
}

func TestAIMemoryNamespaceKeyAndValidation(t *testing.T) {
	project := "project-a"
	agent := "agent-a"
	namespaces := []aimemory.Namespace{
		{TenantID: "tenant-a", UserID: "user-a"},
		{TenantID: "tenant-b", UserID: "user-a"},
		{TenantID: "tenant-a", UserID: "user-b"},
		{TenantID: "tenant-a", UserID: "user-a", AgentID: &agent},
		{TenantID: "tenant-a", UserID: "user-a", ProjectID: &project},
	}
	keys := map[string]struct{}{}
	for _, namespace := range namespaces {
		if err := namespace.Validate(); err != nil {
			t.Fatal(err)
		}
		key := namespace.Key()
		if _, exists := keys[key]; exists {
			t.Fatalf("namespace key collision: %q", key)
		}
		keys[key] = struct{}{}
	}
	for _, namespace := range []aimemory.Namespace{{}, {TenantID: "tenant-a", UserID: ""}, {TenantID: "tenant-a\x00user-a", UserID: "user-b"}, {TenantID: "tenant-a", UserID: "user-a", AgentID: new(string)}} {
		if err := namespace.Validate(); !errors.Is(err, aimemory.ErrInvalidMemory) {
			t.Errorf("invalid namespace accepted: %#v: %v", namespace, err)
		}
	}
}

func TestAIMemoryContentHashStable(t *testing.T) {
	const expected = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if hash := aimemory.ContentHash("hello"); hash != expected {
		t.Fatalf("content hash = %s, want %s", hash, expected)
	}
}

func TestAIMemoryOutcomeLanguageIsNotTransient(t *testing.T) {
	for _, statement := range []string{"这次分批导入顺利完成", "本次批量导入卡在超时", "这一次先检查表头后进展顺利"} {
		if aimemory.TransientText(statement) {
			t.Errorf("outcome statement was treated as a temporary instruction: %q", statement)
		}
	}
	for _, instruction := range []string{"仅这次用表格", "本轮不记", "暂时别保存"} {
		if !aimemory.TransientText(instruction) {
			t.Errorf("temporary instruction was not recognized: %q", instruction)
		}
	}
}
