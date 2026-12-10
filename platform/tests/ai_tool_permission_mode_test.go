package tests

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
)

func TestToolPermissionModeMatrix(t *testing.T) {
	for _, tc := range []struct {
		effect              aitool.SideEffect
		risk                aitool.Risk
		explicit, ask, auto bool
	}{
		{aitool.SideEffectRead, aitool.RiskLow, false, false, false},
		{aitool.SideEffectRead, aitool.RiskHigh, false, true, false},
		{aitool.SideEffectNone, aitool.RiskLow, true, true, false},
		{aitool.SideEffectWrite, aitool.RiskLow, false, true, false},
		{aitool.SideEffectExternal, aitool.RiskLow, false, true, false},
		{aitool.SideEffectPaid, aitool.RiskLow, false, true, false},
		{aitool.SideEffectDestructive, aitool.RiskLow, false, true, true},
	} {
		d := aitool.Definition{Risk: tc.risk, SideEffect: tc.effect, RequiresConfirmation: tc.explicit}
		for mode, want := range map[aitool.PermissionMode]bool{aitool.PermissionAsk: tc.ask, aitool.PermissionAuto: tc.auto, aitool.PermissionFull: false} {
			needs, approved := mode.Confirmation(d)
			if needs != want || approved != (tc.ask && !want) {
				t.Errorf("%s %s/%s explicit=%v: ask=%v approved=%v", mode, tc.effect, tc.risk, tc.explicit, needs, approved)
			}
		}
	}
	for _, mode := range []aitool.PermissionMode{"", "ALL", "wizard", " auto"} {
		if (ai.AgentRunStartRequest{ToolPermissionMode: &mode}).Validate(context.Background()) == nil ||
			(ai.MessageCreateRequest{ToolPermissionMode: &mode}).Validate(context.Background()) == nil {
			t.Fatalf("accepted invalid mode %q", mode)
		}
	}
}

func permissionTestActor(key string) context.Context {
	return auth.WithContext(context.Background(), &auth.Context{Authenticated: true, Realm: auth.RealmTenant,
		TenantID: "tenant-a", PrincipalID: "user-a", SessionID: "session-a", AuthVersion: 1, IdempotencyKey: key})
}

func TestToolPermissionsAcrossProcessesPostgres(t *testing.T) {
	db := openConversationDocumentTestDB(t)
	if err := ai.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	messages := ai.NewConversationService(db, nil)
	runtime := ai.NewAgentRuntimeService(db, messages, nil, nil, nil, nil, nil, nil)
	for _, mode := range []aitool.PermissionMode{aitool.PermissionAsk, aitool.PermissionAuto, aitool.PermissionFull} {
		t.Run(string(mode), func(t *testing.T) {
			ctx := permissionTestActor("start-" + string(mode))
			store := tenantdata.GuardedDB(db).WithContext(ctx)
			conv := ai.Conversation{ID: "conv-" + string(mode), TenantID: "tenant-a", OwnerUserID: "user-a", Title: "Permissions", AgentID: "agent-a", AgentVersionID: "version-a", Purpose: "workspace", Visibility: "private", Status: "active"}
			if err := store.Create(&conv).Error; err != nil {
				t.Fatal(err)
			}
			request := ai.MessageCreateRequest{ConversationID: conv.ID, ToolPermissionMode: &mode, Content: []aimodelruntime.ContentPart{{Type: aimodelruntime.PartInputText, Text: "Run the test tools"}}}
			if mode == aitool.PermissionAuto {
				// An explicit Start option takes precedence over the message selection.
				request.ToolPermissionMode = nil
			}
			trigger, err := messages.CreateMessage(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			start := ai.AgentRunStartRequest{ConversationID: conv.ID, TriggerMessageID: trigger.(ai.ConversationMessage).ID}
			if mode == aitool.PermissionAuto {
				start.ToolPermissionMode = &mode
			}
			value, err := runtime.Start(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			run := value.(ai.AgentRun)
			if run.ToolPermissionMode != mode {
				t.Fatalf("run mode %q, want %q", run.ToolPermissionMode, mode)
			}

			// A newer message carries a different selection while this run is active.
			changed := aitool.PermissionAsk
			if mode == changed {
				changed = aitool.PermissionFull
			}
			request.ToolPermissionMode = &changed
			queue, err := messages.CreateMessage(permissionTestActor("next-"+string(mode)), request)
			if err != nil || queue.(ai.ConversationMessage).Status != "queued" {
				t.Fatalf("queue: %v %v", queue, err)
			}

			scope := ai.ToolScope{ID: "scope-" + run.ID, TenantID: run.TenantID, PrincipalID: run.UserID,
				PrincipalKind: run.PrincipalKind, Realm: string(auth.RealmTenant), SessionID: run.SessionID, AuthVersion: run.AuthVersion,
				AgentRunID: &run.ID, ConversationID: &conv.ID, ExpiresAt: time.Now().Add(time.Hour)}
			if err := store.Create(&scope).Error; err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestToolPermissionWorkerSubprocess$")
			cmd.Env = append(os.Environ(), "AINP_PERMISSION_TEST_SCHEMA="+schema, "AINP_PERMISSION_TEST_SCOPE="+scope.ID)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("worker: %v %s", err, output)
			}

			var confirmationCount int64
			if err := store.Model(&ai.ToolConfirmation{}).Where("scope_id=?", scope.ID).Count(&confirmationCount).Error; err != nil {
				t.Fatal(err)
			}
			expectedConfirmations := map[aitool.PermissionMode]int64{aitool.PermissionAsk: 2, aitool.PermissionAuto: 1, aitool.PermissionFull: 0}
			if confirmationCount != expectedConfirmations[mode] {
				t.Fatalf("unexpected confirmation count %d", confirmationCount)
			}
			for _, effect := range []aitool.SideEffect{aitool.SideEffectRead, aitool.SideEffectWrite, aitool.SideEffectDestructive} {
				needs := mode == aitool.PermissionAsk && effect != aitool.SideEffectRead || mode == aitool.PermissionAuto && effect == aitool.SideEffectDestructive
				var inv ai.ToolInvocation
				if err := store.Where("agent_run_id=? AND tool_call_id=?", run.ID, string(effect)).First(&inv).Error; err != nil {
					t.Fatal(err)
				}
				wantApproved := !needs && effect != aitool.SideEffectRead
				if inv.ToolPermissionMode != mode || inv.AutoApproved != wantApproved || (inv.ConfirmationID != nil) != needs ||
					(needs && inv.Status != "waiting_confirmation") || (!needs && inv.Status != "completed") {
					t.Fatalf("%s invocation mode=%s auto=%v status=%s confirmation=%v", effect, inv.ToolPermissionMode, inv.AutoApproved, inv.Status, inv.ConfirmationID)
				}
			}
		})
	}
}

func TestToolPermissionWorkerSubprocess(t *testing.T) {
	schema := os.Getenv("AINP_PERMISSION_TEST_SCHEMA")
	if schema == "" {
		t.Skip("invoked by the permissions integration test")
	}
	db, err := database.Open(os.Getenv("AINP_TEST_DATABASE_DSN") + " search_path=" + schema)
	if err != nil {
		t.Fatal(err)
	}
	ctx := permissionTestActor("worker")
	registry := aitool.NewRegistry()
	var defs []aitool.Definition
	for _, name := range []string{"read", "write", "destructive", "critical"} {
		d := toolFixture("action:demo."+name, name, "Test tool "+name)
		if name == "critical" {
			d.Risk = aitool.RiskCritical
		} else {
			d.SideEffect = aitool.SideEffect(name)
		}
		defs = append(defs, d)
	}
	executor := &fakeToolExecutor{}
	if err := registry.RegisterProvider(&fakeToolProvider{source: aitool.SourceAction, tools: defs}, executor); err != nil {
		t.Fatal(err)
	}
	signer, err := aitool.NewHandleSigner(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	service := ai.NewToolService(db, registry, signer, nil)
	for _, d := range defs {
		loaded, err := service.Load(ctx, ai.ToolLoadRequest{ScopeID: os.Getenv("AINP_PERMISSION_TEST_SCOPE"), ToolIDs: []string{d.ID}})
		if err != nil {
			t.Fatal(err)
		}
		before := executor.calls.Load()
		_, err = service.Execute(ctx, ai.ToolExecuteRequest{Handle: loaded.(ai.ToolLoadResponse).Tools[0].Handle, ToolCallID: d.Name, Arguments: json.RawMessage(`{"supplier_id":"s1"}`)})
		if d.Risk == aitool.RiskCritical {
			if !isAppErrorCode(err, errs.CodeForbidden) || executor.calls.Load() != before {
				t.Fatalf("critical tool not forbidden: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
}
