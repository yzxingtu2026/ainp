package tests

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/yzxingtu2026/ainp/platform/framework/aiknowledge"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	einomodel "github.com/yzxingtu2026/ainp/platform/framework/einoadapter/model"
	"github.com/yzxingtu2026/ainp/platform/framework/tenant"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/conversation"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/knowledge"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/modelruntime"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/tooling"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func TestWorkflowAgentMultimodalIsolation(t *testing.T) {
	for index, name := range []string{"product-A", "product-B"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := knowledgeContext("tenant-"+name, "user-"+name, aimodelruntime.AliasPermission)
			assets := generatedImageResolver{images: map[string][]byte{mediaID: batchPNG(t, index+1), mediaID2: batchPNG(t, index+3)}}
			doc := kindRef("a0a2cc9d-e194-40ad-95e3-82d018d3e615", "file", "text/plain")
			lookup := func(ctx context.Context, id string) (workflow.MediaRef, error) {
				if auth.MustFromContext(ctx).PrincipalID != "user-"+name {
					return workflow.MediaRef{}, auth.ErrAuthorizationInvalid
				}
				if id == doc.AttachmentID {
					return doc, nil
				}
				img, err := assets.Resolve(ctx, aimodelruntime.AssetResolveRequest{AttachmentID: id})
				if err != nil {
					return workflow.MediaRef{}, err
				}
				return workflow.MediaRef{AttachmentID: id, Revision: img.Revision, MediaType: "image", MIME: img.MIME}, nil
			}
			first, _ := lookup(ctx, mediaID)
			second, _ := lookup(ctx, mediaID2)
			node := agentNode(t, `{"mode":"custom","system_prompt":"fixed","arguments":{"model_alias":"chat","message":"`+name+`","references":[{"path":"$nodes/draw/images/0"},{"path":"$input/manual"},{"path":"$input/photos"}]}}`)
			cfg, err := workflow.ReadAgent(node)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := workflow.Arguments(node, json.RawMessage(mustJSON(map[string]any{"manual": doc, "photos": []workflow.MediaRef{second}, "private": "unbound-user"})), workflow.Outputs{"draw": mustJSON(map[string]any{"images": []workflow.MediaRef{first}, "unbound": "unbound-history"}), "other": "private"})
			if err != nil {
				t.Fatal(err)
			}
			pinned, err := workflow.PinAgentArguments(ctx, raw, lookup)
			if err != nil {
				t.Fatal(err)
			}
			req, err := cfg.Request(pinned)
			if err != nil || !slices.Equal(req.References, []workflow.MediaRef{first, doc, second}) {
				t.Fatal("order or revision", err)
			}
			model := req.ModelRequest("", "chat", cfg.ChatOptions, 512, "run-"+name)
			if model.Instructions != "fixed" || len(model.Messages) != 1 || model.Messages[0].Content[2].Type != aimodelruntime.PartInputFile {
				t.Fatal("unexpected context")
			}
			docs := &conversationDocumentResolverFake{document: &aimodelruntime.ResolvedDocument{MIME: doc.MIME, OriginalName: "manual.txt", ParserVersion: "fixture", Sections: []aimodelruntime.DocumentSection{{Text: "private-manual-" + name}}}}
			conversations := conversation.NewConversationService(nil, assets)
			conversations.SetDocumentResolver(docs)
			model.Messages, err = conversations.ExpandDocumentMessages(ctx, model.Messages)
			if err != nil || docs.calls != 1 {
				t.Fatal("document expansion", err)
			}
			part := model.Messages[0].Content[2]
			if part.Type != aimodelruntime.PartDerivedText || part.DerivedSource == nil || !part.DerivedSource.Untrusted || part.DerivedSource.Revision != doc.Revision {
				t.Fatal("missing document provenance")
			}
			invocations := modelruntime.NewInvocationService(nil, nil, nil)
			invocations.SetAssetResolver(assets)
			release, err := invocations.ResolveRequestImages(ctx, &model)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			m := workflowChatModel(aimodel.ProtocolOpenAI, aimodel.FeatureVision)
			m.Capabilities.InputModalities = append(m.Capabilities.InputModalities, aimodel.ModalityImage)
			base, err := (einomodel.Factory{}).New(ctx, einoadapter.ChatModelConfig{Model: m, ModelAlias: "chat"})
			if err != nil {
				t.Fatal(err)
			}
			input, err := base.(einoadapter.RuntimeModel).EinoInput(model)
			if err != nil || len(input) != 1 {
				t.Fatal("Eino conversion", err)
			}
			parts := input[0].UserInputMultiContent
			if len(parts) != 4 || parts[0].Text != name || parts[2].Text != part.Text || !strings.Contains(parts[2].Text, "private-manual-"+name) {
				t.Fatal("mixed document order")
			}
			for pos, id := range map[int]string{1: mediaID, 3: mediaID2} {
				image := parts[pos].Image
				if image == nil || image.Base64Data == nil || *image.Base64Data != base64.StdEncoding.EncodeToString(assets.images[id]) {
					t.Fatal("wrong image", pos)
				}
			}
			if strings.Contains(mustJSON(input), "unbound-") || bytes.Contains(pinned, []byte("private-manual")) || bytes.Contains(pinned, []byte("base64")) {
				t.Fatal("unbound or transient input escaped")
			}
			loop := agentNode(t, `{"mode":"reference","agent_code":"helper","agent_version":1,"arguments":{"message":"current","references":[{"path":"$item"}]}}`)
			raw, err = workflow.Arguments(loop, nil, nil, &workflow.ItemScope{Index: index, Item: json.RawMessage(mustJSON(second))})
			if err != nil {
				t.Fatal(err)
			}
			pinned, err = workflow.PinAgentArguments(ctx, raw, lookup)
			if err != nil || strings.Contains(string(pinned), first.AttachmentID) || !strings.Contains(string(pinned), second.Revision) {
				t.Fatal("loop isolation", err)
			}
		})
	}
}

func TestWorkflowAgentInputValidation(t *testing.T) {
	ctx := knowledgeContext("tenant-a", "owner", aimodelruntime.AliasPermission)
	r := workflow.NewRuntimeRegistry()
	if err := workflow.RegisterBuiltins(r); err != nil {
		t.Fatal(err)
	}
	image := fixtureImage(mediaID)
	file := kindRef(mediaID2, "file", "application/pdf")
	config := func(refs ...any) workflow.Node {
		return agentNode(t, fmt.Sprintf(`{"mode":"custom","arguments":{"model_alias":"chat","message":"read","references":%s}}`, mustJSON(refs)))
	}
	n := config(image, file, map[string]any{"path": "$input/photo"})
	if err := r.ValidateConfig("agent", n.Config); err != nil {
		t.Fatal(err)
	}
	graph := workflow.Graph{Nodes: []workflow.Node{n}}
	fixed, err := graph.FixedMedia()
	if err != nil || !graph.UsesMedia() || !slices.Equal(fixed, []workflow.MediaRef{image, file}) {
		t.Fatal("fixed material retention")
	}
	for _, bad := range []any{map[string]any{"path": "$input/image", "attachment_id": mediaID}, map[string]any{"path": "$input/photo", "base64": "private"}, kindRef(mediaID, "file", "image/png"), kindRef(mediaID, "audio", "audio/wav")} {
		if r.ValidateConfig("agent", config(bad).Config) == nil {
			t.Fatal("unsafe reference")
		}
	}
	lookup := func(ctx context.Context, id string) (workflow.MediaRef, error) {
		if auth.MustFromContext(ctx).TenantID != "tenant-a" || id != mediaID {
			return workflow.MediaRef{}, errors.New("unavailable")
		}
		return image, nil
	}
	for _, bad := range []any{file, kindRef(mediaID, "file", "application/pdf"), workflow.MediaRef{AttachmentID: mediaID, Revision: strings.Repeat("a", 64), MediaType: "image"}, []any{image, image, image, image, image}, map[string]any{"path": "$input/another"}, map[string]any{"attachment_id": mediaID, "url": "https://example.org"}} {
		if _, err := workflow.PinAgentArguments(ctx, json.RawMessage(mustJSON(map[string]any{"references": bad})), lookup); err == nil {
			t.Fatal("unsafe input")
		}
	}
	if _, err := workflow.AuthorizedMedia(ctx, lookup, auth.MustFromContext(ctx), auth.MustFromContext(knowledgeContext("tenant-b", "other")), mediaID); err == nil {
		t.Fatal("cross tenant")
	}
	model := workflowChatModel(aimodel.ProtocolOpenAI)
	models := workflowChatFixture{"chat": model}
	service := conversation.NewAgentRuntimeService(nil, nil, nil, nil, conversation.NewContextCompactionService(nil, nil, models), nil, nil, nil)
	validate := func(n workflow.Node) error {
		c, err := workflow.ReadAgent(n)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.ValidateWorkflowAgent(ctx, c)
		return err
	}
	if validate(config(image)) == nil || validate(config(file)) != nil {
		t.Fatal("text model media capabilities")
	}
	model.Capabilities.Features = append(model.Capabilities.Features, aimodel.FeatureVision)
	model.Capabilities.InputModalities = append(model.Capabilities.InputModalities, aimodel.ModalityImage)
	model.Limits.MaxInputImages = 1
	if validate(config(image, file)) != nil || validate(config(image, image)) == nil {
		t.Fatal("model image limit")
	}
}

type nodeKnowledgeFixture struct{ denied bool }

func (f *nodeKnowledgeFixture) WorkflowKnowledge(_ context.Context, _ string, codes []string) ([]workflow.KnowledgeOption, error) {
	if f.denied {
		return nil, workflow.ErrKnowledgeDenied
	}
	if !slices.Equal(codes, []string{"catalog"}) {
		return nil, workflow.ErrKnowledgeUnavailable
	}
	return []workflow.KnowledgeOption{{Code: "catalog"}}, nil
}

func TestWorkflowAgentKnowledgeScope(t *testing.T) {
	ctx := knowledgeContext("tenant-a", "owner", aimodelruntime.AliasPermission)
	models := workflowChatFixture{"chat": workflowChatModel(aimodel.ProtocolOpenAI, aimodel.FeatureToolCalling)}
	registry := aitool.NewRegistry()
	if err := registry.RegisterSlot(knowledge.New(func(_ context.Context, _ aitool.RuntimeScope, d aitool.Definition) (aitool.Definition, bool, error) {
		return d, false, nil
	}, nil)); err != nil {
		t.Fatal(err)
	}
	service := conversation.NewAgentRuntimeService(nil, nil, nil, tooling.NewToolService(nil, registry, nil, nil), conversation.NewContextCompactionService(nil, nil, models), nil, nil, nil)
	fixture := &nodeKnowledgeFixture{}
	service.SetWorkflowKnowledge(fixture)
	c, err := workflow.ReadAgent(agentNode(t, `{"mode":"custom","arguments":{"model_alias":"chat","message":"read"},"knowledge_codes":["catalog"]}`))
	if err != nil {
		t.Fatal(err)
	}
	tools, err := service.ValidateWorkflowAgent(ctx, c)
	if err != nil || !slices.Equal(tools, []string{knowledge.ToolID}) {
		t.Fatal("explicit scope", err)
	}
	scoped := workflow.WithKnowledgeScope(ctx, "one", c.KnowledgeCodes)
	c.KnowledgeCodes[0] = "missing"
	if workflow.KnowledgeCodes(scoped, "two") != nil || !slices.Equal(workflow.KnowledgeCodes(scoped, "one"), []string{"catalog"}) {
		t.Fatal("scope reused")
	}
	if _, err = service.ValidateWorkflowAgent(ctx, c); !errors.Is(err, workflow.ErrKnowledgeUnavailable) {
		t.Fatal(err)
	}
	citation := aiknowledge.Citation{DocumentID: "source", ChunkID: "chunk", SourceRevision: "v1"}
	resolver := aiknowledge.NewFake()
	resolver.Documents["source"] = aiknowledge.DocumentRef{SourceRevision: "v1"}
	resolver.ReadableDocs["source"] = true
	workflow.RememberKnowledge(scoped, "one", []aiknowledge.Citation{citation})
	if err := workflow.CheckKnowledgeSources(scoped, "one", resolver); err != nil {
		t.Fatal(err)
	}
	resolver.ReadableDocs["source"] = false
	if !errors.Is(workflow.CheckKnowledgeSources(scoped, "one", resolver), workflow.ErrKnowledgeDenied) {
		t.Fatal("prior evidence survived revocation")
	}
	fixture.denied = true
	if _, err = service.ValidateWorkflowAgent(ctx, c); !errors.Is(err, workflow.ErrKnowledgeDenied) {
		t.Fatal(err)
	}
	c.KnowledgeCodes = nil
	if tools, err = service.ValidateWorkflowAgent(ctx, c); err != nil || len(tools) != 0 {
		t.Fatal("clear did not disable search")
	}
}

func TestWorkflowAgentKnowledgeAuthorization(t *testing.T) {
	retriever, access, doc, db := prepareKnowledgeRetrieval(t)
	tool := knowledge.NewKnowledgeTool(db, access, retriever)
	ctx := ingestionContext()
	options, err := tool.WorkflowKnowledge(ctx, "", nil)
	if err != nil || len(options) != 1 || options[0].ID != doc.KnowledgeBaseID {
		t.Fatal("ready catalog", err)
	}
	codes := []string{options[0].Code}
	if _, err = tool.WorkflowKnowledge(ctx, uuid.NewString(), codes); !errors.Is(err, workflow.ErrKnowledgeDenied) {
		t.Fatal("unbound reference", err)
	}
	if _, err = tool.WorkflowKnowledge(knowledgeContext("tenant-a", "other"), "", codes); !errors.Is(err, workflow.ErrKnowledgeDenied) {
		t.Fatal("private base", err)
	}
	if _, err = tool.WorkflowKnowledge(knowledgeContext("tenant-b", "owner-a"), "", codes); err == nil {
		t.Fatal("cross-tenant base")
	}
	if err = db.Model(&knowledge.KnowledgeBase{}).Where("id=?", doc.KnowledgeBaseID).Update("status", "disabled").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = tool.WorkflowKnowledge(ctx, "", codes); !errors.Is(err, workflow.ErrKnowledgeUnavailable) {
		t.Fatal("disabled base", err)
	}
}

// Exercise the real workflow job, registry, scope, load, execution and ledger.
// Only model replies and retrieval ranking are deterministic substitutes.
func TestWorkflowAgentKnowledgeTurns(t *testing.T) {
	for _, hit := range []bool{false, true} {
		t.Run(fmt.Sprint(hit), func(t *testing.T) {
			f := workflowModelFixture(t)
			token := workflowOwnerToken(t, f)
			grantWorkflowChat(t, f)
			seedWorkflowChat(t, f, true)
			db := tenant.GuardedDB(f.platform.DB).WithContext(f.ownerCtx)
			var deployment modelruntime.Deployment
			if err := db.First(&deployment, "code=?", "test-chat").Error; err != nil {
				t.Fatal(err)
			}
			base := knowledge.KnowledgeBase{ID: uuid.NewString(), TenantID: "tenant-a", AccountID: "user-a", Code: "kb_manual", Name: "Manual", Visibility: aiknowledge.VisibilityPrivate, Status: aiknowledge.KnowledgeBaseEnabled, EmbeddingAlias: "fixture", ChunkingConfig: aiknowledge.ChunkingConfig{Strategy: aiknowledge.ChunkingFixedTokens, ChunkSize: 100, ChunkOverlap: 10}, RetrievalConfig: aiknowledge.RetrievalConfig{TopK: 5, MinScore: 0.1, MaxContextTokens: 4000}}
			if err := db.Create(&base).Error; err != nil {
				t.Fatal(err)
			}
			version := knowledge.KnowledgeIndexVersion{ID: uuid.NewString(), TenantID: "tenant-a", KnowledgeBaseID: base.ID, Version: 1, Status: aiknowledge.IndexReady, EmbeddingAlias: "fixture", EmbeddingDeploymentID: deployment.ID, EmbeddingDimensions: 3, PreprocessingVersion: "fixture", ParserVersion: "fixture", ChunkingVersion: "fixture", ConfigHash: strings.Repeat("a", 64)}
			if err := db.Create(&version).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&base).Update("current_index_version_id", version.ID).Error; err != nil {
				t.Fatal(err)
			}
			fake := aiknowledge.NewFake()
			fake.ReadableKBs[base.ID] = true
			fake.ReadableDocs["doc"] = true
			fake.Documents["doc"] = aiknowledge.DocumentRef{SourceRevision: "v1"}
			fake.Retrieval = []aiknowledge.RetrievedChunk{{Citation: aiknowledge.Citation{KnowledgeBaseID: "unselected", ChunkID: "other"}, Score: 1, Text: "other-base-content"}}
			if hit {
				fake.Retrieval = append(fake.Retrieval, aiknowledge.RetrievedChunk{Citation: aiknowledge.Citation{KnowledgeBaseID: base.ID, DocumentID: "doc", ChunkID: "chunk", IndexVersionID: version.ID, SourceRevision: "v1"}, Score: 1, Text: "private-manual-content", Untrusted: true})
			}
			tool := knowledge.NewKnowledgeTool(f.platform.DB, fake, fake)
			if err := f.tools.Registry().RegisterSlot(knowledge.New(tool.Project, tool)); err != nil {
				t.Fatal(err)
			}
			f.runtime.SetWorkflowKnowledge(tool)
			events := execToolCallEvents("search", `{"query":"manual"}`)
			events[1].Item.ToolName = tooling.ModelToolName(knowledge.ToolID)
			adapter := &scriptedStreamAdapter{responses: [][]aimodelruntime.StreamEvent{events, execFinalEvents("safe")}}
			f.runtime.SetModelRuntime(migratedRuntimeModelFactory{source: adapter})
			f.platform.App.WorkflowAgent = f.runtime
			_, node, err := executeModelWorkflow(t, f, token, "agent", map[string]any{"mode": "custom", "knowledge_codes": []string{base.Code}, "arguments": map[string]string{"message": "product", "model_alias": "fake-chat"}}, "")
			if err != nil || node.Status != studio.Succeeded || adapter.calls != 2 {
				t.Fatal("knowledge execution", err, node.Error)
			}
			var result workflow.AgentOutput
			if json.Unmarshal(node.OutputJSON, &result) != nil || result.Knowledge == nil {
				t.Fatal("missing search summary")
			}
			status := "empty"
			if hit {
				status = "recalled"
			}
			if result.Knowledge.Status != status || len(result.Knowledge.Sources) != map[bool]int{true: 1, false: 0}[hit] {
				t.Fatal("wrong retrieval outcome")
			}
			sent := mustJSON(adapter.requests[1].Messages)
			if strings.Contains(sent, "other-base-content") || strings.Contains(sent, "private-manual-content") != hit || strings.Contains(adapter.requests[1].Instructions, "manual-content") {
				t.Fatal("incorrect knowledge scope or role")
			}
			var inv tooling.ToolInvocation
			if err := db.First(&inv, "agent_run_id=?", result.AgentRunID).Error; err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(inv.ResultJSON)+string(node.InputJSON)+string(node.OutputJSON), "manual-content") {
				t.Fatal("retrieved body persisted")
			}
		})
	}
}
