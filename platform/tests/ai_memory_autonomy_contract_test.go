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

func TestAIMemorySemanticDecisionsReachModel(t *testing.T) {
	for _, statement := range []string{"临时文件以后统一存放在项目目录", "仅这次用表格，以后默认用列表", "本轮不记", "公司网站的文档中要标注工具返回的来源", "全公司都使用这个网站", "工具输出包括 token 用量", "修改密码页面的配色", "不要保存原图，以后统一导出小图", "for now, use the website"} {
		if aimemory.UnsafeText(statement) || !aimemory.HistoryTextAllowed(statement) {
			t.Errorf("semantic veto: %q", statement)
		}
	}
}
