package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagent"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/state"
	tenantdata "github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/host"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
)

type contributedSlot struct {
	definition aitool.Definition
	visible    bool
	visibility *bool
}

func (s contributedSlot) Definition() aitool.Definition       { return s.definition }
func (s contributedSlot) DiscoveryMode() aitool.DiscoveryMode { return aitool.DiscoveryProgressive }
func (s contributedSlot) Project(_ context.Context, _ aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
	if s.visibility != nil {
		return d, *s.visibility, nil
	}
	return d, s.visible, nil
}
func (s contributedSlot) Metadata() aitool.RuntimeMetadata {
	return aitool.RuntimeMetadata{StepType: "tool_execute", InvocationClass: "orders_summary", BudgetCategory: "orders_summary", MaxCallsPerRun: 3}
}
func (s contributedSlot) Execute(context.Context, aitool.LoadedTool, json.RawMessage) (*aitool.Result, error) {
	return &aitool.Result{Status: aitool.ResultStatusCompleted, Summary: "done"}, nil
}

type plainModule struct{ id string }

func (m plainModule) ID() string              { return m.id }
func (m plainModule) Register(*app.App) error { return nil }

type slotModule struct {
	id         string
	slots      []aitool.RuntimeSlot
	contribute bool
}

func (m slotModule) ID() string                      { return m.id }
func (m slotModule) Register(*app.App) error         { return nil }
func (m slotModule) ToolSlots() []aitool.RuntimeSlot { return m.slots }
func (m slotModule) AgentContractContributions() []aiagent.ContractContribution {
	if !m.contribute {
		return nil
	}
	return []aiagent.ContractContribution{{TargetKey: "system.operations", TargetVersion: "1.0.0", AllowedToolCapabilities: []string{"orders"}}}
}

func testContributedSlot() contributedSlot {
	return contributedSlot{visible: true, definition: aitool.Definition{
		ID: "plugin:orders.summary", Source: aitool.SourcePlugin, Name: "orders_summary",
		TitleForHuman: "订单摘要", DescriptionForLLM: "Read orders summary", DescriptionForHuman: "Read orders summary", ResultSummary: "Summary returned",
		Capability: "orders", PermissionRefs: []string{"orders:read"}, InputSchema: json.RawMessage(`{"type":"object"}`),
		Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingProgressive,
		RuntimeRef: "orders.summary", SchemaVersion: 1, Status: "enabled",
	}}
}

func TestHostToolSlotProviderBootAndSafety(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set; real PostgreSQL required")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	slot := testContributedSlot()
	visibility := true
	slot.visibility = &visibility
	duplicateID := slot
	duplicateID.definition.ID = "builtin:page.capture"
	duplicateID.definition.Source = aitool.SourceBuiltin
	duplicateRef := slot
	duplicateRef.definition.RuntimeRef = "page.capture"
	meta := slot
	meta.definition.ID, meta.definition.Source = "meta:orders.summary", aitool.SourceMeta
	action := slot
	action.definition.ID, action.definition.Source = "action:orders.summary", aitool.SourceAction
	missing := slot
	missing.definition.Capability = "uncovered_orders"
	for _, tc := range []struct {
		name      string
		modules   []host.Module
		wantError string
		wantSlot  bool
	}{
		{name: "no provider", modules: []host.Module{plainModule{id: "example.plain"}}},
		{name: "contributed", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{slot}, contribute: true}}, wantSlot: true},
		{name: "duplicate tool id", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{duplicateID}, contribute: true}}, wantError: "example.orders"},
		{name: "duplicate runtime ref", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{duplicateRef}, contribute: true}}, wantError: "example.orders"},
		{name: "meta source", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{meta}, contribute: true}}, wantError: "example.orders"},
		{name: "action source", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{action}, contribute: true}}, wantError: "example.orders"},
		{name: "uncovered capability", modules: []host.Module{slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{missing}}}, wantError: "uncovered_orders"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := "ainp_slot_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
			if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })
			cfg := hostTestConfig(dsn+" search_path="+schema, t.TempDir())
			platform, err := host.OpenInstalled(context.Background(), cfg, host.WithModules(tc.modules...))
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("boot error = %v, want %q", err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { platform.App.Outbox = nil; _ = platform.Close() })
			definition, present := platform.App.ToolRegistry.Get(slot.definition.ID)
			if present != tc.wantSlot {
				t.Fatalf("contributed slot present = %v, want %v", present, tc.wantSlot)
			}
			if !tc.wantSlot {
				contract, ok := platform.App.AgentContracts.Get("system.operations", "1.0.0")
				if !ok || len(contract.AllowedToolCapabilities) != 4 || !slices.Contains(contract.AllowedToolCapabilities, "system") || !slices.Contains(contract.AllowedToolCapabilities, "operations") || !slices.Contains(contract.AllowedToolCapabilities, "ai") || !slices.Contains(contract.AllowedToolCapabilities, "workflow") || contract.BaseInstructions == "" {
					t.Fatalf("builtin Contract changed without a Slot provider: %#v", contract)
				}
				if _, ok := platform.App.ToolRegistry.Get("builtin:page.capture"); !ok {
					t.Fatal("builtin page capture Slot disappeared")
				}
				return
			}
			contract, ok := platform.App.AgentContracts.Get("system.operations", "1.0.0")
			if !ok || !slices.Contains(contract.AllowedToolCapabilities, "orders") {
				t.Fatalf("contribution missing: %#v", contract)
			}
			actor := &auth.Context{Authenticated: true, Permissions: []string{"orders:read"}}
			if !definition.VisibleToActor(actor) {
				t.Fatal("authorized actor cannot see slot")
			}
			actor.Permissions = nil
			if definition.VisibleToActor(actor) {
				t.Fatal("unauthorized actor can see slot")
			}
			projected, visible, err := platform.App.ToolRegistry.Project(context.Background(), aitool.RuntimeScope{}, definition)
			if err != nil || !visible || projected.ID != definition.ID {
				t.Fatalf("projection = %#v %v %v", projected, visible, err)
			}
			executor, ok := platform.App.ToolRegistry.ExecutorFor(definition)
			if !ok {
				t.Fatal("slot executor missing")
			}
			result, err := executor.Execute(context.Background(), aitool.LoadedTool{Definition: definition}, json.RawMessage(`{}`))
			if err != nil || result.Status != aitool.ResultStatusCompleted {
				t.Fatalf("execute = %#v %v", result, err)
			}
			assertContributedToolScope(t, platform, contract, definition, &visibility)
		})
	}
}

func assertContributedToolScope(t *testing.T, platform *host.Platform, contract aiagent.Contract, definition aitool.Definition, visibility *bool) {
	t.Helper()
	actor := &auth.Context{Authenticated: true, TenantID: "slot-tenant", PrincipalID: "slot-user", SessionID: "slot-session", AuthVersion: 1, Realm: auth.RealmTenant, Permissions: []string{"orders:read"}}
	ctx := auth.WithContext(context.Background(), actor)
	signer, err := aitool.NewHandleSigner(strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	service := tooling.NewToolService(platform.DB, platform.App.ToolRegistry, signer, platform.App.Outbox.Writer)
	sources, _ := json.Marshal(contract.AllowedToolSources)
	capabilities, _ := json.Marshal(contract.AllowedToolCapabilities)
	allowedTools, _ := json.Marshal([]string{definition.ID})
	scope := tooling.ToolScope{
		ID: uuid.NewString(), TenantID: actor.TenantID, PrincipalID: actor.PrincipalID, Realm: string(actor.Realm), SessionID: actor.SessionID, AuthVersion: actor.AuthVersion,
		AllowedSourcesJSON: sources, AllowedCapabilitiesJSON: capabilities, AllowedToolsJSON: allowedTools,
		LoadedToolsJSON: json.RawMessage(`[]`), ReferenceEvidenceJSON: json.RawMessage(`[]`), ExpiresAt: time.Now().Add(time.Hour),
	}
	fixtureDB, err := tenantdata.MigrationDB(platform.DB)
	if err != nil {
		t.Fatal(err)
	}
	if err := fixtureDB.Create(&scope).Error; err != nil {
		t.Fatal(err)
	}
	searched, err := service.Search(ctx, tooling.ToolSearchRequest{ScopeID: scope.ID, Query: "orders summary"})
	if err != nil || !registryHasMatch(searched.(tooling.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == definition.ID }) {
		t.Fatalf("authorized search = %#v, error=%v", searched, err)
	}
	actor.Permissions = nil
	searched, err = service.Search(ctx, tooling.ToolSearchRequest{ScopeID: scope.ID, Query: "orders summary"})
	if err != nil || registryHasMatch(searched.(tooling.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == definition.ID }) {
		t.Fatalf("unauthorized search = %#v, error=%v", searched, err)
	}
	if _, err := service.Load(ctx, tooling.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{definition.ID}}); err == nil {
		t.Fatal("unauthorized load succeeded")
	}
	actor.Permissions = []string{"orders:read"}
	loaded, err := service.Load(ctx, tooling.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{definition.ID}})
	if err != nil {
		t.Fatal(err)
	}
	response := loaded.(tooling.ToolLoadResponse)
	if len(response.Tools) != 1 {
		t.Fatalf("load = %#v", response)
	}
	result, err := service.Execute(ctx, tooling.ToolExecuteRequest{Handle: response.Tools[0].Handle, ToolCallID: "slot-call", Arguments: json.RawMessage(`{}`)})
	if err != nil || result == nil {
		t.Fatalf("governed execute = %#v, error=%v", result, err)
	}
	*visibility = false
	defer func() { *visibility = true }()
	_, visible, err := platform.App.ToolRegistry.Project(ctx, aitool.RuntimeScope{}, definition)
	if err != nil || visible {
		t.Fatalf("disabled projection = %v, error=%v", visible, err)
	}
	searched, err = service.Search(ctx, tooling.ToolSearchRequest{ScopeID: scope.ID, Query: "orders summary"})
	if err != nil || registryHasMatch(searched.(tooling.ToolSearchResponse).Items, func(item aitool.Candidate) bool { return item.ID == definition.ID }) {
		t.Fatalf("disabled search = %#v, error=%v", searched, err)
	}
	if _, err := service.Load(ctx, tooling.ToolLoadRequest{ScopeID: scope.ID, ToolIDs: []string{definition.ID}}); err == nil {
		t.Fatal("disabled load succeeded")
	}
	if _, err := service.Execute(ctx, tooling.ToolExecuteRequest{Handle: response.Tools[0].Handle, ToolCallID: "slot-call-disabled", Arguments: json.RawMessage(`{}`)}); err == nil {
		t.Fatal("disabled execution succeeded")
	}
}

func TestContributedSlotProjectionCanOnlyNarrow(t *testing.T) {
	slot := testContributedSlot()
	slot.visible = false
	registry := aitool.NewRegistry()
	if err := registry.RegisterSlot(slot); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	d, _ := registry.Get(slot.definition.ID)
	_, visible, err := registry.Project(context.Background(), aitool.RuntimeScope{}, d)
	if err != nil || visible {
		t.Fatalf("hidden slot projected: visible=%v error=%v", visible, err)
	}
}

func TestHostToolSlotCatalogConsistentAcrossAPIAndWorkerProcesses(t *testing.T) {
	dsn := os.Getenv("AINP_TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set; real PostgreSQL required")
	}
	root, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "ainp_slot_topology_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	if err := root.Exec(fmt.Sprintf(`CREATE SCHEMA %q`, schema)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Exec(fmt.Sprintf(`DROP SCHEMA %q CASCADE`, schema)).Error })

	module := slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{testContributedSlot()}, contribute: true}
	composition, err := host.New(host.WithModules(module))
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	cfg := hostTestConfig(dsn+" search_path="+schema, filepath.Join(workDir, "storage"))
	cfg.StateFile = filepath.Join(workDir, "state.yaml")

	apiPlatform, err := composition.OpenInstalled(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	apiCatalog := slotCatalogEntries(apiPlatform.App.ToolRegistry.List())
	apiPlatform.App.Outbox = nil
	if err := apiPlatform.Close(); err != nil {
		t.Fatal(err)
	}

	enabled := true
	redisAddr := hostTestRedisAddr()
	cfg.Jobs.Enabled = &enabled
	cfg.Redis.Addr = redisAddr
	if err := state.Save(cfg.StateFile, &state.State{Installed: true, DSN: dsn, Redis: state.Redis{Addr: redisAddr}, Jobs: state.Jobs{Enabled: &enabled}}); err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(workDir, "worker-catalog.json")
	command := exec.Command(os.Args[0], "-test.run=^TestHostToolSlotWorkerEntryProcess$")
	command.Env = append(os.Environ(),
		"AINP_HOST_SLOT_TEST_DSN="+dsn,
		"AINP_HOST_SLOT_TEST_SCHEMA="+schema,
		"AINP_HOST_SLOT_TEST_STATE="+cfg.StateFile,
		"AINP_HOST_SLOT_TEST_STORAGE="+filepath.Join(workDir, "worker-storage"),
		"AINP_HOST_SLOT_TEST_CATALOG="+catalogPath,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("worker subprocess failed: %v\n%s", err, output)
	}
	encoded, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	var workerCatalog []slotCatalogEntry
	if err := json.Unmarshal(encoded, &workerCatalog); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(apiCatalog, func(e slotCatalogEntry) bool { return e.ID == "plugin:orders.summary" }) {
		t.Fatalf("API catalog is missing the contributed Slot: %#v", apiCatalog)
	}
	if !reflect.DeepEqual(apiCatalog, workerCatalog) {
		t.Fatalf("API/Worker tool catalog mismatch: api=%v worker=%v", apiCatalog, workerCatalog)
	}
}

func TestHostToolSlotWorkerEntryProcess(t *testing.T) {
	dsn := os.Getenv("AINP_HOST_SLOT_TEST_DSN")
	if dsn == "" {
		t.Skip("worker subprocess only")
	}
	enabled := true
	cfg := hostTestConfig(dsn+" search_path="+os.Getenv("AINP_HOST_SLOT_TEST_SCHEMA"), os.Getenv("AINP_HOST_SLOT_TEST_STORAGE"))
	cfg.StateFile = os.Getenv("AINP_HOST_SLOT_TEST_STATE")
	cfg.Jobs.Enabled = &enabled
	cfg.Redis.Addr = hostTestRedisAddr()
	composition, err := host.New(host.WithModules(slotModule{id: "example.orders", slots: []aitool.RuntimeSlot{testContributedSlot()}, contribute: true}))
	if err != nil {
		t.Fatal(err)
	}
	worker, err := composition.OpenWorker(context.Background(), cfg, job.WorkerProfile{Concurrency: 1, Queues: map[string]int{job.QueueDefault: 1}})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(slotCatalogEntries(worker.Platform.App.ToolRegistry.List()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("AINP_HOST_SLOT_TEST_CATALOG"), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	worker.Platform.App.Outbox = nil
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
}

type slotCatalogEntry struct {
	ID         string        `json:"id"`
	Source     aitool.Source `json:"source"`
	Capability string        `json:"capability"`
	RuntimeRef string        `json:"runtime_ref"`
	SchemaHash string        `json:"schema_hash"`
	Status     string        `json:"status"`
}

func slotCatalogEntries(definitions []aitool.Definition) []slotCatalogEntry {
	entries := make([]slotCatalogEntry, 0, len(definitions))
	for _, definition := range definitions {
		entries = append(entries, slotCatalogEntry{
			ID: definition.ID, Source: definition.Source, Capability: definition.Capability,
			RuntimeRef: definition.RuntimeRef, SchemaHash: definition.SchemaHash, Status: definition.Status,
		})
	}
	return entries
}

func hostTestRedisAddr() string {
	if addr := os.Getenv("AINP_TEST_REDIS_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:6379"
}
