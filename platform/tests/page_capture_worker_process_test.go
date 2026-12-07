package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/database"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/menu"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/storage"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/navigation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/pagecapture"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/system/attachments"
)

type pageCaptureCompatibleModelFactory struct{ baseURL string }

func (f pageCaptureCompatibleModelFactory) NewChatModel(ctx context.Context, alias string, _ ...aimodel.Feature) (einoadapter.ChatModel, error) {
	return (einomodel.Factory{}).New(ctx, einoadapter.ChatModelConfig{
		ModelAlias: alias,
		Model: &aimodel.ResolvedModel{
			Protocol: aimodel.ProtocolOpenAICompatible, BaseURL: f.baseURL,
			RemoteModelID: "fixture", Credential: "fixture-key", ModelType: aimodel.ModelTypeChat,
			Capabilities: aimodel.Capabilities{
				InputModalities: []aimodel.Modality{aimodel.ModalityText, aimodel.ModalityImage},
				Features:        []aimodel.Feature{aimodel.FeatureStreaming, aimodel.FeatureToolCalling, aimodel.FeatureVision},
			},
		},
	})
}

// This helper is launched by the PostgreSQL integration test in a new OS
// process. It reconstructs the worker from persisted DB and object storage.
func TestPageCaptureWorkerProcessHelper(t *testing.T) {
	if os.Getenv("AINP_PAGE_CAPTURE_WORKER_HELPER") != "1" {
		t.Skip("worker helper is invoked by page capture integration test")
	}
	dsn, storeDir, baseURL, runID := os.Getenv("AINP_PAGE_CAPTURE_WORKER_DSN"), os.Getenv("AINP_PAGE_CAPTURE_WORKER_STORE"), os.Getenv("AINP_PAGE_CAPTURE_WORKER_BASE"), os.Getenv("AINP_PAGE_CAPTURE_WORKER_RUN")
	if dsn == "" || storeDir == "" || baseURL == "" || runID == "" {
		t.Fatal("worker helper configuration is incomplete")
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewLocalObjectStore(storage.LocalConfig{RootDir: storeDir}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := attachment.NewTransferTokenService("0123456789abcdef0123456789abcdef", "ainp-test")
	if err != nil {
		t.Fatal(err)
	}
	policies := attachment.NewPolicyRegistry()
	if err := policies.Register(ai.NewPageCaptureAttachmentPolicy(db)); err != nil {
		t.Fatal(err)
	}
	assets := attachments.NewAttachmentService(db, store, tokens, policies, nil)
	contracts, err := ai.NewBuiltinAgentContractRegistry()
	if err != nil {
		t.Fatal(err)
	}
	resolver := stubVisionModelResolver{visionAliases: map[string]bool{"vision-chat": true}}
	registry := aitool.NewRegistry()
	signer, err := aitool.NewHandleSigner("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	tools := ai.NewToolService(db, registry, signer, nil)
	invocations := ai.NewInvocationService(db, resolver, nil)
	invocations.SetToolProjector(tools)
	invocations.SetAssetResolver(assets)
	conversations := ai.NewConversationService(db, assets)
	compactions := ai.NewContextCompactionService(db, conversations, resolver)
	runtime := ai.NewAgentRuntimeService(db, conversations, invocations, tools, compactions, nil, staticAuthProvider{}, nil, stubRuntimeContextProvider{})
	runtime.SetModelRuntime(pageCaptureCompatibleModelFactory{baseURL: baseURL})
	runtime.SetAgentContracts(contracts)
	runtime.SetPageCaptureDependencies(assets, assets)
	if err := tooling.RegisterBuiltins(registry,
		navigation.New(menu.NewRegistry()), navigation.NewHelp(menu.NewRegistry(), menu.NewHelpRegistry()),
		pagecapture.New(resolver, runtime.LookupRunModelAlias)); err != nil {
		t.Fatal(err)
	}
	metaDefs := []aitool.Definition{
		{ID: "meta:tool.search", Source: aitool.SourceMeta, Name: "tool.search", TitleForHuman: "工具搜索", DescriptionForLLM: "search", DescriptionForHuman: "search", Capability: "ai", InputSchema: json.RawMessage(`{"type":"object"}`), Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingDirect, BindingGroup: "tool_discovery", RuntimeRef: "tool.search", SchemaVersion: 1, Status: "enabled"},
		{ID: "meta:tool.load", Source: aitool.SourceMeta, Name: "tool.load", TitleForHuman: "工具加载", DescriptionForLLM: "load", DescriptionForHuman: "load", Capability: "ai", InputSchema: json.RawMessage(`{"type":"object"}`), Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingDirect, BindingGroup: "tool_discovery", RuntimeRef: "tool.load", SchemaVersion: 1, Status: "enabled"},
		{ID: "meta:action.call", Source: aitool.SourceMeta, Name: "action.call", TitleForHuman: "执行系统操作", DescriptionForLLM: "call", DescriptionForHuman: "call", Capability: "ai", InputSchema: json.RawMessage(`{"type":"object"}`), Risk: aitool.RiskLow, SideEffect: aitool.SideEffectRead, BindingMode: aitool.BindingOptional, LoadingMode: aitool.LoadingDirect, BindingGroup: "tool_discovery", RuntimeRef: "action.call", SchemaVersion: 1, Status: "enabled"},
	}
	if err := registry.RegisterProvider(&aitool.StaticProvider{ProviderSource: aitool.SourceMeta, Definitions: metaDefs}, aitool.ExecuteFunc(func(context.Context, aitool.LoadedTool, json.RawMessage) (*aitool.Result, error) {
		return &aitool.Result{Status: "completed", Summary: "ok"}, nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	ownerCtx := auth.WithContext(context.Background(), &auth.Context{
		Authenticated: true, TenantID: "tenant-a", PrincipalID: "user-a",
		Principal:     auth.PrincipalRef{Kind: auth.PrincipalKindAccount, ID: "user-a"},
		ClientSurface: auth.TenantConsoleSurface, Audience: auth.TenantAudience, Realm: auth.RealmTenant,
		SessionID: "sess-owner", AuthVersion: 1,
	})
	if err := runtime.Execute(ownerCtx, runID, "worker-process"); err != nil {
		t.Fatal(err)
	}
}

func validateResumedCaptureHTTPRequest(r *http.Request, image []byte) error {
	if r.URL.Path != "/v1/chat/completions" {
		return fmt.Errorf("unexpected endpoint %s", r.URL.Path)
	}
	var body struct {
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				ID string `json:"id"`
			} `json:"tool_calls"`
			ToolCallID string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return err
	}
	roles := make([]string, len(body.Messages))
	for i, message := range body.Messages {
		roles[i] = message.Role
	}
	firstConversation := 0
	for firstConversation < len(roles) && roles[firstConversation] == "system" {
		firstConversation++
	}
	if firstConversation == 0 || strings.Join(roles[firstConversation:], ",") != "user,assistant,tool,user" {
		return fmt.Errorf("unexpected message roles %s", strings.Join(roles, ","))
	}
	call, result, captured := body.Messages[firstConversation+1], body.Messages[firstConversation+2], body.Messages[firstConversation+3]
	if len(call.ToolCalls) != 1 || call.ToolCalls[0].ID == "" || result.ToolCallID != call.ToolCalls[0].ID {
		return fmt.Errorf("capture tool call/result pairing was lost")
	}
	var parts []struct {
		Type     string `json:"type"`
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if err := json.Unmarshal(captured.Content, &parts); err != nil || len(parts) != 2 || parts[0].Type != "text" || parts[1].Type != "image_url" {
		return fmt.Errorf("capture image content shape is invalid")
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(parts[1].ImageURL.URL, prefix) {
		return fmt.Errorf("capture image URL is not a PNG data URL")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(parts[1].ImageURL.URL, prefix))
	if err != nil || !bytes.Equal(decoded, image) {
		return fmt.Errorf("capture image bytes changed across worker process")
	}
	return nil
}
