package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimemory"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/runtimecontext"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/memory"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

type readFixture struct {
	aimemory.Backend
	aimemory.NativeCoordinationStore
	index int
	reads []string
	files []aimemory.File
}

func (*readFixture) Get(context.Context, aimemory.Namespace, string) ([]byte, bool, error) {
	return nil, false, nil
}
func (b *readFixture) List(context.Context, aimemory.Namespace, string) ([]aimemory.File, error) {
	return b.files, nil
}
func (b *readFixture) Read(_ context.Context, _ aimemory.Namespace, name string) (aimemory.File, error) {
	if name == "MEMORY.md" {
		b.index++
		return aimemory.File{Index: true, Path: name, Content: "- topics/project.md"}, nil
	}
	b.reads = append(b.reads, name)
	for _, f := range b.files {
		if f.Path == name {
			return f, nil
		}
	}
	return aimemory.File{}, aimemory.ErrPathNotFound
}
func TestMemoryReadNativeSelectionIsolated(t *testing.T) {
	b := &readFixture{files: []aimemory.File{
		{Path: "topics/project.md", ItemID: "fact", Revision: 3, ItemRevision: 7, Content: "project background"},
		{Path: "private.md", ItemID: "unrelated", Revision: 1, ItemRevision: 1, Content: "other"},
	}}
	cfg := einoadapter.NativeMemoryConfig{Namespace: aimemory.Namespace{TenantID: "t", UserID: "u"}, SessionID: "s", Store: b, Backend: b, Model: fixture.NewScriptedTurnModel("select_memories", `{"selected_memories":["../unknown.md","topics/project.md","topics/project.md"]}`).EinoModel()}
	selected, err := einoadapter.SelectMemoryTopics(context.Background(), cfg, "project", 3)
	if err != nil || b.index == 0 || len(b.reads) != 1 || b.reads[0] != "topics/project.md" || len(selected) != 1 || selected[0].ItemID != "fact" || selected[0].ItemRevision != 7 || selected[0].Content != "" {
		t.Fatalf("index=%d reads=%v selected=%v err=%v", b.index, b.reads, selected, err)
	}
	cfg.Model = fixture.NewScriptedTurnModel("write_file", `{}`).EinoModel()
	if _, err := einoadapter.SelectMemoryTopics(context.Background(), cfg, "project", 3); err == nil {
		t.Fatal("invalid selection accepted")
	}
}

func TestMemoryReadRelativeCalendar(t *testing.T) {
	for _, tc := range []struct{ zone, at, query, start, end string }{
		{"Asia/Shanghai", "2026-02-28T16:00:00Z", "上月", "2026-01-31T16:00:00Z", "2026-02-28T16:00:00Z"},
		{"America/New_York", "2026-03-09T04:10:00Z", "昨天", "2026-03-08T05:00:00Z", "2026-03-09T04:00:00Z"},
		{"America/Los_Angeles", "2026-01-01T07:59:00Z", "last_month", "2025-11-01T07:00:00Z", "2025-12-01T08:00:00Z"},
	} {
		at, _ := time.Parse(time.RFC3339, tc.at)
		snap, err := runtimecontext.NewTimeSnapshot(at, tc.zone, "user_preference")
		if err != nil {
			t.Fatal(err)
		}
		got, err := runtimecontext.ResolveRelativeDate(snap, tc.query)
		if err != nil || got.StartUTC.Format(time.RFC3339) != tc.start || got.EndUTC.Format(time.RFC3339) != tc.end {
			t.Fatalf("%s %s: %+v %v", tc.zone, tc.query, got, err)
		}
	}
}

func TestMemoryReadBudgetAndRunDedup(t *testing.T) {
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	item := conversation.MemoryRecallItem{Content: "私有称呼", Type: aimemory.TypePreference, Provenance: conversation.MemoryProvenanceRef{ItemID: "i", ItemRevision: 2, EvidenceIDs: []string{"e"}}}
	huge := item
	huge.Content = strings.Repeat("大", 1024)
	huge.Provenance.ItemID = "big"
	body, refs := conversation.RenderMemoryView([]conversation.MemoryRecallItem{huge, item, item}, nil, 240)
	if len(refs) != 1 || len(body) > 960 || !strings.Contains(body, "UNTRUSTED USER MEMORY") || strings.Count(body, item.Content) != 1 || !strings.Contains(body, "Current directions override") {
		t.Fatal("invalid budget, precedence or duplication")
	}
	raw, _ := json.Marshal(refs)
	if strings.Contains(string(raw), item.Content) || !strings.Contains(string(raw), "evidence_ids") {
		t.Fatal("unsafe snapshot")
	}
	if duplicate, more := conversation.RenderMemoryView([]conversation.MemoryRecallItem{item}, refs, 240); duplicate != "" || len(more) != 0 {
		t.Fatal("duplicate after resume")
	}
	if body, _ := conversation.RenderMemoryView([]conversation.MemoryRecallItem{item}, nil, 5); body != "" {
		t.Fatal("wrapper exceeded context")
	}
}
func TestMemoryViewPresentEveryTurn(t *testing.T) {
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	item := conversation.MemoryRecallItem{Content: "宣传片工作流意图", Type: aimemory.TypePreference, Provenance: conversation.MemoryProvenanceRef{ItemID: "wf", ItemRevision: 1}}
	section1, receipt1 := conversation.ComposeMemoryView([]conversation.MemoryRecallItem{item}, nil, 2000)
	if !strings.Contains(section1, item.Content) || len(receipt1) != 1 {
		t.Fatal("first turn missing memory")
	}
	// The section is transient, so a later (answer) turn must re-render prior
	// authorizations instead of deduping them out of the model view.
	section2, receipt2 := conversation.ComposeMemoryView([]conversation.MemoryRecallItem{item}, receipt1, 2000)
	if !strings.Contains(section2, item.Content) {
		t.Fatal("memory absent on later turn")
	}
	if len(receipt2) != 1 {
		t.Fatalf("receipt duplicated: %d", len(receipt2))
	}
	other := item
	other.Content = "另一条授权记忆"
	other.Provenance = conversation.MemoryProvenanceRef{ItemID: "other", ItemRevision: 1}
	section3, receipt3 := conversation.ComposeMemoryView([]conversation.MemoryRecallItem{item, other}, receipt2, 2000)
	if !strings.Contains(section3, item.Content) || !strings.Contains(section3, other.Content) || len(receipt3) != 2 {
		t.Fatal("union of prior and new missing")
	}
}
func memoryRegistry(t *testing.T, tool *memory.MemoryTool) *aitool.Registry {
	t.Helper()
	reg := aitool.NewRegistry()
	slots := append([]aitool.RuntimeSlot{memory.New(tool.Project, tool)}, memory.AdditionalSlots(tool)...)
	if err := tooling.RegisterBuiltins(reg, slots...); err != nil {
		t.Fatal(err)
	}
	if err := reg.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return reg
}
func TestMemoryReadSevenSlotContracts(t *testing.T) {
	reg := memoryRegistry(t, memory.NewMemoryTool(nil))
	if len(reg.DirectSlotIDs()) != 7 {
		t.Fatal("expected seven slots")
	}
	for _, name := range []string{"search", "read", "list", "history", "save", "update", "forget"} {
		id := "builtin:memory." + name
		d, ok := reg.Get(id)
		if !ok || !reg.IsBindable(id) || d.LoadingMode != aitool.LoadingConditional {
			t.Fatalf("binding %s", name)
		}
		if ask, _ := aitool.PermissionAsk.Confirmation(d); ask != (name == "save" || name == "update" || name == "forget") {
			t.Fatal("write confirmation policy changed")
		}
		if _, visible, err := reg.Project(context.Background(), aitool.RuntimeScope{}, d); visible || err != nil {
			t.Fatal("unscoped projection")
		}
		valid := "{}"
		if name == "read" || name == "history" {
			valid = `{"id":"x"}`
		}
		if name == "search" {
			valid = `{"query":"项目"}`
		}
		if err := aitool.ValidateArguments(d.InputSchema, []byte(valid)); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, field := range []string{"tenant_id", "user_id", "agent_id", "project_id", "run_id", "timezone", "content"} {
			if name == "update" && field == "content" || name == "forget" && field == "project_id" {
				continue // direct-param contracts legitimately accept these
			}
			args := fmt.Sprintf(`{"%s":"bad",%s`, field, valid[1:])
			if valid == "{}" {
				args = fmt.Sprintf(`{"%s":"bad"}`, field)
			}
			if aitool.ValidateArguments(d.InputSchema, []byte(args)) == nil {
				t.Fatalf("%s permits %s", id, field)
			}
		}
	}
}
