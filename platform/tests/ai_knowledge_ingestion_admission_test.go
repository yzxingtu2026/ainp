package tests

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/aiknowledge"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/aimodelruntime"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"github.com/yzxingtu2026/ainp/platform/framework/job"
	"github.com/yzxingtu2026/ainp/platform/framework/outbox"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	"github.com/yzxingtu2026/ainp/platform/modules/system"
	systemmodel "github.com/yzxingtu2026/ainp/platform/modules/system/model"
	"gorm.io/gorm"
)

// Use the registered retry handler and a real transactional Outbox writer, without
// starting a dispatcher or contacting Redis. No event means no ingestion job.
func ingestionAdmissionService(t *testing.T, db *gorm.DB) (*ai.KnowledgeService, *app.App) {
	t.Helper()
	a := app.New(&config.Config{}, db, nil, nil)
	if err := a.RegisterCapability(capability.Capability{ID: "ai", NameKey: "capability.ai.name"}); err != nil {
		t.Fatal(err)
	}
	links := system.NewAttachmentService(db, nil, nil, a.AttachmentPolicies, nil)
	service := ai.NewKnowledgeService(db, knowledgeResolver{}, nil, links)
	if err := ai.RegisterKnowledge(a, service); err != nil {
		t.Fatal(err)
	}
	if err := outbox.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	var err error
	a.Outbox, err = outbox.NewRuntime(db, config.OutboxConfig{})
	if err != nil {
		t.Fatal(err)
	}
	a.Jobs, err = job.NewRuntime(db, job.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ai.RegisterKnowledgeIngestion(a, service, nil); err != nil {
		t.Fatal(err)
	}
	return service, a
}

func requireIngestionValidation(t *testing.T, err error) {
	t.Helper()
	var appErr *errs.AppError
	if !errors.As(err, &appErr) || appErr.Code != errs.CodeValidation || appErr.MessageKey != "ai.knowledge.embedding_required_for_ingestion" {
		t.Fatalf("expected explicit missing-embedding validation, got %v", err)
	}
}

func knowledgeEventCount(t *testing.T, db *gorm.DB, eventType string) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&outbox.Event{}).Where("event_type=?", eventType).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func TestKnowledgeIngestionAdmissionWithoutEmbedding(t *testing.T) {
	if os.Getenv("AINP_TEST_DATABASE_DSN") == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	for _, alias := range []string{"", " \t "} {
		t.Run("alias="+alias, func(t *testing.T) {
			db := openKnowledgeTestDB(t)
			base, doc := seedIngestion(t, db)
			service, a := ingestionAdmissionService(t, db)
			if err := db.Model(&base).Updates(map[string]any{"status": aiknowledge.KnowledgeBaseDraft, "embedding_alias": alias}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&doc).Updates(map[string]any{"ingestion_status": aiknowledge.DocumentFailed, "ingestion_error_category": "embedding_missing"}).Error; err != nil {
				t.Fatal(err)
			}
			// A valid replacement attachment proves admission fails before changing links.
			next := systemmodel.Attachment{ID: "attachment-next", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/next", OriginalName: "next.txt", ContentType: "text/plain", Size: 32, SHA256: strings.Repeat("b", 64), Status: "ready", UploaderID: "owner-a"}
			if err := db.Create(&next).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := service.CreateDocument(ingestionContext(), ai.KnowledgeDocumentCreateRequest{KnowledgeBaseID: base.ID, AttachmentID: next.ID}); err != nil {
				requireIngestionValidation(t, err)
			} else {
				t.Fatal("create admitted without embedding")
			}
			_, err := service.UpdateDocument(ingestionContext(), ai.KnowledgeDocumentUpdateRequest{ID: doc.ID, AttachmentID: next.ID, Revision: doc.Revision})
			requireIngestionValidation(t, err)
			retry, ok := a.Actions.Get(ai.ActionKnowledgeDocumentRetry)
			if !ok {
				t.Fatal("retry action missing")
			}
			input, err := json.Marshal(ai.KnowledgeIngestionRetryRequest{ID: doc.ID})
			if err != nil {
				t.Fatal(err)
			}
			_, err = retry.Handler(ingestionContext(), input)
			requireIngestionValidation(t, err)
			var current ai.KnowledgeDocument
			if err := db.First(&current, "id=?", doc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if current.AttachmentID != doc.AttachmentID || current.SourceRevision != doc.SourceRevision || current.Revision != doc.Revision || current.IngestionStatus != aiknowledge.DocumentFailed || current.IngestionErrorCategory != "embedding_missing" {
				t.Fatalf("rejected request mutated document: %#v", current)
			}
			var documents, links int64
			if err := db.Model(&ai.KnowledgeDocument{}).Count(&documents).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&systemmodel.AttachmentLink{}).Count(&links).Error; err != nil {
				t.Fatal(err)
			}
			if documents != 1 || links != 0 || knowledgeEventCount(t, db, ai.KnowledgeIngestionRequestedEvent) != 0 {
				t.Fatalf("rejected ingestion left side effects: documents=%d links=%d", documents, links)
			}
			// Scope checks must still precede configuration diagnostics.
			_, err = service.CreateDocument(knowledgeContext("tenant-a", "other"), ai.KnowledgeDocumentCreateRequest{KnowledgeBaseID: base.ID, AttachmentID: next.ID})
			if !isCode(err, errs.CodeNotFound) {
				t.Fatalf("missing-model error exposed another owner's base: %v", err)
			}
		})
	}
}

func TestKnowledgeDeleteWithoutEmbeddingKeepsCleanup(t *testing.T) {
	if os.Getenv("AINP_TEST_DATABASE_DSN") == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	for _, alias := range []string{"", " \t ", "embed"} {
		t.Run("alias="+alias, func(t *testing.T) {
			db := openKnowledgeTestDB(t)
			base, doc := seedIngestion(t, db)
			service, a := ingestionAdmissionService(t, db)
			if err := db.Model(&base).Updates(map[string]any{"status": aiknowledge.KnowledgeBaseDraft, "embedding_alias": alias}).Error; err != nil {
				t.Fatal(err)
			}
			secondAttachment := systemmodel.Attachment{ID: "attachment-second", TenantID: "tenant-a", Provider: "local", ObjectKey: "tenant-a/second", OriginalName: "second.txt", ContentType: "text/plain", Size: 32, SHA256: strings.Repeat("b", 64), Status: "ready", UploaderID: "owner-a"}
			if err := db.Create(&secondAttachment).Error; err != nil {
				t.Fatal(err)
			}
			second := ai.KnowledgeDocument{ID: "doc-second", TenantID: "tenant-a", KnowledgeBaseID: base.ID, AttachmentID: secondAttachment.ID, SourceRevision: secondAttachment.SHA256, ContentType: "text/plain", OriginalName: "second.txt", IngestionStatus: aiknowledge.DocumentPending, Revision: 1}
			if err := db.Create(&second).Error; err != nil {
				t.Fatal(err)
			}
			links := system.NewAttachmentService(db, nil, nil, a.AttachmentPolicies, nil)
			if err := db.Transaction(func(tx *gorm.DB) error {
				_, err := links.BindResource(ingestionContext(), tx, attachment.ResourceLinkRequest{AttachmentID: doc.AttachmentID, ResourceType: ai.KnowledgeDocumentResourceType, ResourceID: doc.ID, Field: "source"})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := service.DeleteDocument(ingestionContext(), ai.KnowledgeDocumentDeleteRequest{ID: doc.ID, Revision: doc.Revision}); err != nil {
				t.Fatal(err)
			}
			var count int64
			if err := db.Model(&ai.KnowledgeDocument{}).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 1 {
				t.Fatalf("delete removed wrong documents: %d", count)
			}
			if err := db.Model(&systemmodel.AttachmentLink{}).Where("resource_id=?", doc.ID).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatal("deleted document source link retained")
			}
			want := int64(0)
			if alias == "embed" {
				want = 1
			}
			if got := knowledgeEventCount(t, db, ai.KnowledgeIngestionRequestedEvent); got != want {
				t.Fatalf("cascade events=%d want=%d", got, want)
			}
			if got := knowledgeEventCount(t, db, ai.KnowledgeCleanupRequestedEvent); got != 1 {
				t.Fatalf("cleanup events=%d want=1", got)
			}
		})
	}
}

type missingEmbeddingResolver struct{ calls int }

func (r *missingEmbeddingResolver) Resolve(ctx context.Context, alias string, req aimodel.CapabilityRequirements) (*aimodel.ResolvedModel, error) {
	r.calls++
	return (knowledgeResolver{}).Resolve(ctx, alias, req)
}

type missingEmbeddingRuntime struct{ calls int }

func (r *missingEmbeddingRuntime) Embed(ctx context.Context, req aimodelruntime.EmbeddingRequest) (*aimodelruntime.EmbeddingResponse, error) {
	r.calls++
	return (ingestionEmbedding{dimensions: 3}).Embed(ctx, req)
}

func TestKnowledgeIngestionMissingEmbeddingRaceAndRecovery(t *testing.T) {
	if os.Getenv("AINP_TEST_DATABASE_DSN") == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	for _, alias := range []string{"", " \t "} {
		t.Run("alias="+alias, func(t *testing.T) {
			db := openKnowledgeTestDB(t)
			base, doc := seedIngestion(t, db)
			service, a := ingestionAdmissionService(t, db)
			payload := ai.KnowledgeIngestionJobPayload{DocumentID: doc.ID, SourceRevision: doc.SourceRevision, Revision: doc.Revision}
			// The event was created while configured; configuration clears before execution.
			if err := db.Model(&base).Updates(map[string]any{"status": aiknowledge.KnowledgeBaseDraft, "embedding_alias": alias}).Error; err != nil {
				t.Fatal(err)
			}
			registry, err := aiknowledge.NewDefaultParserRegistry(aiknowledge.DefaultParseLimits())
			if err != nil {
				t.Fatal(err)
			}
			resolver := &missingEmbeddingResolver{}
			embeddings := &missingEmbeddingRuntime{}
			worker := ai.NewKnowledgeIngestionService(db, ingestionSource{text: "stable text"}, registry, aiknowledge.NewFixedTokenChunker(), resolver, embeddings)
			err = worker.Process(ingestionContext(), payload)
			category, stage, summary := job.ErrorFacts(err)
			if !job.IsPermanent(err) || job.IsRetryable(err) || category != "embedding_missing" || stage != "knowledge.embedding" || summary == "" {
				t.Fatalf("wrong failure facts: %v %q %q %q", err, category, stage, summary)
			}
			var failed ai.KnowledgeDocument
			if err := db.First(&failed, "id=?", doc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if failed.IngestionStatus != aiknowledge.DocumentFailed || failed.IngestionErrorCategory != category {
				t.Fatalf("missing failure category: %#v", failed)
			}
			var versions int64
			if err := db.Model(&ai.KnowledgeIndexVersion{}).Count(&versions).Error; err != nil {
				t.Fatal(err)
			}
			if versions != 0 || resolver.calls != 0 || embeddings.calls != 0 {
				t.Fatalf("missing alias reached downstream: versions=%d resolve=%d embed=%d", versions, resolver.calls, embeddings.calls)
			}
			// A late configuration must be consumed by this same worker on manual retry.
			updated, err := service.UpdateKnowledgeBase(ingestionContext(), ai.KnowledgeBaseUpdateRequest{ID: base.ID, Name: base.Name, Visibility: base.Visibility, EmbeddingAlias: "embed", ChunkingConfig: base.ChunkingConfig, RetrievalConfig: base.RetrievalConfig, Revision: base.Revision})
			if err != nil {
				t.Fatal(err)
			}
			retry, _ := a.Actions.Get(ai.ActionKnowledgeDocumentRetry)
			input, err := json.Marshal(ai.KnowledgeIngestionRetryRequest{ID: doc.ID})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := retry.Handler(ingestionContext(), input); err != nil {
				t.Fatal(err)
			}
			if knowledgeEventCount(t, db, ai.KnowledgeIngestionRequestedEvent) != 1 {
				t.Fatal("configured retry did not enqueue once")
			}
			var pending ai.KnowledgeDocument
			if err := db.First(&pending, "id=?", doc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if pending.IngestionStatus != aiknowledge.DocumentPending || pending.IngestionErrorCategory != "" {
				t.Fatalf("retry did not clear the old failure: %#v", pending)
			}
			if err := worker.Process(ingestionContext(), payload); err != nil {
				t.Fatal(err)
			}
			var ready ai.KnowledgeDocument
			if err := db.First(&ready, "id=?", doc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if ready.IngestionStatus != aiknowledge.DocumentReady || ready.IngestionErrorCategory != "" || ready.CurrentIndexVersionID == nil || resolver.calls != 1 || embeddings.calls != 1 {
				t.Fatalf("retry did not recover: %#v resolve=%d embed=%d", ready, resolver.calls, embeddings.calls)
			}
			configured := updated.(*ai.KnowledgeBase)
			if _, err := service.UpdateKnowledgeBaseStatus(ingestionContext(), ai.KnowledgeBaseStatusRequest{ID: base.ID, Status: aiknowledge.KnowledgeBaseEnabled, Revision: configured.Revision}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKnowledgeDraftWithoutEmbeddingRemainsLegal(t *testing.T) {
	db := openKnowledgeTestDB(t)
	service, _ := ingestionAdmissionService(t, db)
	value, err := service.CreateKnowledgeBase(ingestionContext(), ai.KnowledgeBaseCreateRequest{Name: "Draft", Visibility: aiknowledge.VisibilityPrivate, ChunkingConfig: aiknowledge.ChunkingConfig{Strategy: aiknowledge.ChunkingFixedTokens, ChunkSize: 100, ChunkOverlap: 10}, RetrievalConfig: aiknowledge.RetrievalConfig{TopK: 5, MaxContextTokens: 4000}})
	if err != nil {
		t.Fatal(err)
	}
	base := value.(ai.KnowledgeBase)
	if base.Status != aiknowledge.KnowledgeBaseDraft || base.EmbeddingAlias != "" {
		t.Fatalf("draft changed: %#v", base)
	}
	_, err = service.UpdateKnowledgeBaseStatus(ingestionContext(), ai.KnowledgeBaseStatusRequest{ID: base.ID, Status: aiknowledge.KnowledgeBaseEnabled, Revision: base.Revision})
	var appErr *errs.AppError
	if !errors.As(err, &appErr) || appErr.Code != errs.CodeValidation || appErr.MessageKey != "ai.knowledge.embedding_required" {
		t.Fatalf("enable gate changed: %v", err)
	}
}

func TestKnowledgeIngestionAdmissionRechecksConfiguration(t *testing.T) {
	if os.Getenv("AINP_TEST_DATABASE_DSN") == "" {
		t.Skip("AINP_TEST_DATABASE_DSN is not set")
	}
	for _, operation := range []string{"create", "update", "retry"} {
		t.Run(operation, func(t *testing.T) {
			db := openKnowledgeTestDB(t)
			base, doc := seedIngestion(t, db)
			service, a := ingestionAdmissionService(t, db)
			// Clear configuration after the first base read. This deterministically puts
			// the change between request preflight and the transaction's locked re-read.
			changed := false
			const callback = "test:clear_knowledge_embedding_after_preflight"
			if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
				if changed || tx.Statement.Table != "ai_knowledge_bases" {
					return
				}
				changed = true
				tx.AddError(db.Model(&ai.KnowledgeBase{}).Where("id=?", base.ID).Updates(map[string]any{"status": aiknowledge.KnowledgeBaseDraft, "embedding_alias": ""}).Error)
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Callback().Query().Remove(callback) })
			var err error
			switch operation {
			case "create":
				_, err = service.CreateDocument(ingestionContext(), ai.KnowledgeDocumentCreateRequest{KnowledgeBaseID: base.ID, AttachmentID: doc.AttachmentID})
			case "update":
				_, err = service.UpdateDocument(ingestionContext(), ai.KnowledgeDocumentUpdateRequest{ID: doc.ID, AttachmentID: doc.AttachmentID, Revision: doc.Revision})
			case "retry":
				retry, _ := a.Actions.Get(ai.ActionKnowledgeDocumentRetry)
				input, marshalErr := json.Marshal(ai.KnowledgeIngestionRetryRequest{ID: doc.ID})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				_, err = retry.Handler(ingestionContext(), input)
			}
			if !changed {
				t.Fatal("configuration race was not exercised")
			}
			requireIngestionValidation(t, err)
			if knowledgeEventCount(t, db, ai.KnowledgeIngestionRequestedEvent) != 0 {
				t.Fatal("stale preflight enqueued ingestion")
			}
			var current ai.KnowledgeDocument
			if err := db.First(&current, "id=?", doc.ID).Error; err != nil {
				t.Fatal(err)
			}
			if current.Revision != doc.Revision || current.IngestionStatus != doc.IngestionStatus || current.AttachmentID != doc.AttachmentID {
				t.Fatalf("stale preflight mutated document: %#v", current)
			}
		})
	}
}
