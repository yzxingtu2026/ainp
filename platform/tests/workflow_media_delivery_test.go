package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/config"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/workflowgraph"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
)

const mediaMarker = "MEDIA_TEST_DO_NOT_PERSIST"
const markedMediaURL = "https://files.example.invalid/download?token=" + mediaMarker

type sourceFixture struct {
	workflow.MediaRuntime
	allowed bool
	expiry  time.Time
}

func (s sourceFixture) OriginalImageURL(context.Context, workflow.MediaRef) (string, time.Time, bool) {
	return "https://source.example.invalid/object?sig=" + mediaMarker, s.expiry, s.allowed
}

func TestWorkflowMediaDeliveryAndRefresh(t *testing.T) {
	cfg := new(config.Config)
	cfg.MCP.BaseURL = "https://api.example.invalid"
	a := app.New(cfg, nil, nil, nil)
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	act, _ := a.Actions.Get("workflow.media_resolve")
	if act.Meta.AI.ExposeTool || act.Meta.WorkflowRiskAllowed() || act.Meta.Audit == nil || !*act.Meta.Audit {
		t.Fatal("sensitive delivery must stay outside node and tool outputs")
	}
	ctx := workflowActor("a", "workflow.run_get")
	ref := fixtureImage(mediaID)
	revoked := false
	tokens, err := attachment.NewTransferTokenService("synthetic-fixture", "test")
	if err != nil {
		t.Fatal(err)
	}
	ttl := time.Nanosecond
	a.WorkflowDownload = func(ctx context.Context, id, revision string) (workflow.MediaDelivery, error) {
		ac := auth.MustFromContext(ctx)
		if revoked || ac.TenantID != "a" || id != ref.AttachmentID || revision != "" && revision != ref.Revision {
			return workflow.MediaDelivery{}, errors.New("denied")
		}
		token, _, exp, err := tokens.Issue(attachment.IssueTransferInput{TenantID: ac.TenantID, PrincipalID: ac.PrincipalID, AttachmentID: id, Op: attachment.OpDownload, Variant: "original", Size: 20, TTL: ttl})
		return workflow.MediaDelivery{MediaRef: ref, URL: "/download?token=" + token, URLExpiresAt: exp.Format(time.RFC3339)}, err
	}
	resolve := func(ctx context.Context, rev string) (workflow.MediaDelivery, error) {
		raw, _ := json.Marshal(map[string]string{"attachment_id": ref.AttachmentID, "revision": rev})
		got, err := a.Actions.Invoke(ctx, act.ID, raw)
		d, _ := got.(workflow.MediaDelivery)
		return d, err
	}
	legacy, err := resolve(ctx, "")
	if err != nil || legacy.OriginalURL != nil || legacy.OriginalURLReason == "" || legacy.Revision != ref.Revision {
		t.Fatal("byte-only legacy source", err)
	}
	checkToken := func(d workflow.MediaDelivery) bool {
		u, err := url.Parse(d.URL)
		if err != nil || u.Host != "api.example.invalid" {
			t.Fatal("unexpected transfer origin")
		}
		claims, err := tokens.Parse(u.Query().Get("token"))
		return err == nil && claims.AttachmentID == ref.AttachmentID && claims.Variant == "original"
	}
	if checkToken(legacy) {
		t.Fatal("expired token accepted")
	}
	ttl = time.Minute
	for _, tc := range []struct{ allowed, expired bool }{{true, false}, {false, false}, {true, true}} {
		expiry := time.Now().Add(time.Minute)
		if tc.expired {
			expiry = time.Now().Add(-time.Minute)
		}
		a.WorkflowMedia = sourceFixture{allowed: tc.allowed, expiry: expiry}
		d, err := resolve(ctx, ref.Revision)
		want := tc.allowed && !tc.expired
		if err != nil || !checkToken(d) || d.URL == legacy.URL || (d.OriginalURL != nil) != want || (d.OriginalURLExpiresAt != nil) != want || d.OriginalURLReason == "" {
			t.Fatal("incorrect refresh, permission or source availability", err)
		}
		if want && (*d.OriginalURL == d.URL || !strings.Contains(*d.OriginalURL, mediaMarker)) {
			t.Fatal("original URL substituted")
		}
	}
	ref.MediaType = "video"
	a.WorkflowMedia = sourceFixture{allowed: true, expiry: time.Now().Add(time.Minute)}
	if d, err := resolve(ctx, ref.Revision); err != nil || d.OriginalURL != nil {
		t.Fatal("video exposed a provider URL")
	}
	for _, actor := range []context.Context{workflowActor("b", "*"), workflowActor("a", "workflow.run")} {
		if _, err := resolve(actor, ""); err == nil {
			t.Fatal("unauthorized refresh")
		}
	}
	if _, err := resolve(ctx, strings.Repeat("0", 64)); err == nil {
		t.Fatal("stale revision")
	}
	revoked = true
	if _, err := resolve(ctx, ref.Revision); err == nil {
		t.Fatal("revoked refresh")
	}
}

func TestWorkflowMediaDeliveryIsolation(t *testing.T) {
	g, r := iterationGraph(t)
	g.Nodes[1].Type = "image.generate"
	g.Nodes[1].Config = map[string]any{"waive_confirmation": true, "arguments": map[string]any{"prompt": "fixture"}}
	g.Nodes[2].Type = "http"
	cfg := map[string]any{"url": "https://recipient.example.invalid", "method": "POST", "body_type": "json", "body": map[string]any{"asset": map[string]any{"$media_url": "${$nodes/accounts/images/0}"}}}
	g.Nodes[2].Config = cfg
	g.Nodes[3].Config["mapping"] = map[string]any{"status": "$nodes/loop/status_code"}
	item := workflow.GeneratedAttachment{MediaRef: fixtureImage(mediaID)}
	image, err := workflow.ImageOutput([]workflow.GeneratedAttachment{item})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(image)
	store := new(workflowTestStore)
	var snapshots []json.RawMessage
	exec := workflowExecFunc(func(ctx context.Context, n workflow.Node, parents workflow.Outputs) (json.RawMessage, error) {
		switch n.Type {
		case "trigger.manual":
			return json.RawMessage("{}"), nil
		case "image.generate":
			return raw, nil
		case "http":
			c, err := workflow.HTTPConfig(n.Config, nil, parents)
			if err != nil {
				return nil, err
			}
			if err = workflow.PrepareHTTPMedia(n.Config, &c, func(ref workflow.MediaRef) (string, error) {
				if ref != item.MediaRef {
					return "", errors.New("wrong reference")
				}
				return markedMediaURL, nil
			}); err != nil || c.MediaURLs["asset"] != markedMediaURL {
				return nil, errors.New("late resolution failed")
			}
			snapshot, _ := json.Marshal(c)
			snapshots = append(snapshots, snapshot)
			return json.RawMessage(`{"status_code":200}`), nil
		}
		return workflow.Arguments(n, nil, parents)
	})
	p, err := workflowgraph.Compile(t.Context(), g, r, exec, store)
	if err != nil {
		t.Fatal(err)
	}
	results, err := p.Run(t.Context(), "media-checkpoint")
	if err != nil || store.writes == 0 {
		t.Fatal("checkpoint run", err)
	}
	run, err := g.RunOutput(results)
	if err != nil || string(run) != `{"status":200}` {
		t.Fatal("incorrect end output", err)
	}
	history, _ := json.Marshal([]any{g, results, run, snapshots})
	if bytes.Contains(history, []byte(mediaMarker)) || bytes.Contains(store.data, []byte(mediaMarker)) {
		t.Fatal("delivery persisted")
	}
	for _, v := range []any{markedMediaURL, "prefix " + markedMediaURL, map[string]any{"original_url": "https://source.example.invalid/" + mediaMarker}, map[string]any{markedMediaURL: "key"}} {
		input, _ := json.Marshal(map[string]any{"payload": v})
		if _, err := g.PrepareInput(input); err == nil || strings.Contains(err.Error(), mediaMarker) {
			t.Fatal("unsafe input or error")
		}
	}
	unsafe := map[string]any{"url": "${$input/target}", "method": "POST", "body_type": "json", "body": cfg["body"]}
	if r.ValidateConfig("http", unsafe) == nil {
		t.Fatal("dynamic recipient accepted")
	}
	g.Nodes[1].Config["arguments"].(map[string]any)["prompt"] = "embedded " + markedMediaURL
	if g.Validate(r) == nil {
		t.Fatal("signed graph accepted")
	}
	path := filepath.Join(t.TempDir(), "workflow.log")
	log := logging.InitConfig(logging.Config{Outputs: []string{"file"}, Format: "json", File: logging.FileConfig{Path: path}})
	defer logging.Init("info", "json")
	logging.Info(t.Context(), "download", "url", markedMediaURL)
	log.Close()
	content, err := os.ReadFile(path)
	if err != nil || len(content) == 0 || bytes.Contains(content, []byte(mediaMarker)) {
		t.Fatal("unsafe log", err)
	}
}

func TestWorkflowHTTPFixtureMediaReflection(t *testing.T) {
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !bytes.Contains(body, []byte(mediaMarker)) {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("X-Reflected", mediaMarker)
		w.Write(body)
	})
	c := httpnode.Config{URL: fixtureURL, Method: "POST", BodyType: "json", Body: map[string]any{"asset": "stable"}, MediaURLs: map[string]string{"asset": markedMediaURL}}
	res, err := httpnode.Execute(t.Context(), c, httpnode.Credential{})
	raw, _ := json.Marshal(res)
	if err != nil || res.StatusCode != 200 || len(res.Headers) != 0 || res.Body != "" || bytes.Contains(raw, []byte(mediaMarker)) {
		t.Fatal("reflected delivery data", err)
	}
}
