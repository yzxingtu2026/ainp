package tests

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/credential"
	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	"github.com/yzxingtu2026/ainp/platform/framework/prompt"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	"github.com/yzxingtu2026/ainp/platform/framework/websearch"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai"
	readslot "github.com/yzxingtu2026/ainp/platform/modules/ai/experience/webreading"
	slot "github.com/yzxingtu2026/ainp/platform/modules/ai/experience/websearch"
	"github.com/yzxingtu2026/ainp/platform/modules/system/settings"
	module "github.com/yzxingtu2026/ainp/platform/modules/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

type searchStore struct {
	emptySettingStore
	values map[string]any
}

func (s searchStore) Get(_ context.Context, tenantID, key string) (*setting.StoredValue, error) {
	if tenantID != "t1" || key != websearch.SettingKey {
		return nil, nil
	}
	return &setting.StoredValue{SchemaVersion: 1, Revision: 1, Values: s.values}, nil
}

func searchSettings(t *testing.T) (*setting.Provider, map[string]any) {
	t.Helper()
	a := app.New(nil, nil, nil, nil)
	if err := settings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	def, ok := a.Settings.GetDefinition(websearch.SettingKey)
	if !ok || def.Scope != setting.ScopeTenant || def.GroupKey != "web_search" || len(def.Fields) != 7 {
		t.Fatal("missing tenant web search definition")
	}
	for _, field := range def.Fields {
		if field.Type != setting.FieldSecret {
			continue
		}
		when := field.VisibleWhen
		if field.Key == "aliyun_api_key" {
			if when == nil || len(when.AnyOf) != 2 || when.AnyOf[0].Field != "provider" || when.AnyOf[1].Field != "read_provider" || when.AnyOf[0].Eq != "aliyun" || when.AnyOf[1].Eq != "aliyun" {
				t.Fatal("both selectors must reveal the shared secret")
			}
			continue
		}
		if field.Key != "bocha_api_key" || when == nil || when.Field != "provider" || when.Eq != strings.TrimSuffix(field.Key, "_api_key") {
			t.Fatalf("secret %s must cascade on provider", field.Key)
		}
	}
	values := setting.DefaultValues(def)
	if values["provider"] != "bocha" || values["max_results"] != float64(5) || values["timeout_seconds"] != float64(30) || len(values) != 5 || values["read_provider"] != "builtin" || values[webreader.ReadMaxResponseMiBKey] != float64(webreader.ReadDefaultMiB) {
		t.Fatal("unsafe or missing defaults")
	}
	cipher, err := credential.NewAESGCMCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bocha", "aliyun"} {
		field := name + "_api_key"
		values[field], err = cipher.Encrypt(context.Background(), name+"-fixture", setting.SecretAAD("t1", websearch.SettingKey, field, 1))
		if err != nil {
			t.Fatal(err)
		}
	}
	return setting.NewProvider(a.Settings, searchStore{values: values}, cipher), values
}

func TestWebSearchWire(t *testing.T) {
	provider, values := searchSettings(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
			t.Error("unexpected search transport")
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["query"] != "云栖大会" {
			t.Error("wrong query")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Host + r.URL.Path {
		case "api.bocha.cn/v1/web-search":
			if r.Header.Get("Authorization") != "Bearer bocha-fixture" || body["count"] != float64(1) || body["include"] != "example.com" || body["freshness"] != "oneWeek" || body["summary"] != true || len(body) != 5 {
				t.Error("Bocha mapping")
			}
			io.WriteString(w, `{"code":200,"data":{"webPages":{"value":[{"name":"越界","url":"https://example.com.evil.test/"},{"name":"标题","url":"https://news.example.com/doc","summary":"摘要","snippet":"短","datePublished":"2026-10-21"},{"name":"第二条","url":"https://example.com/2"}]}}}`)
		case "cloud-iqs.aliyuncs.com/search/unified":
			params, _ := body["advancedParams"].(map[string]any)
			if r.Header.Get("Authorization") != "Bearer aliyun-fixture" || body["timeRange"] != "OneWeek" || body["engineType"] != "CNLiteBasic" || params["includeSites"] != "example.com" || params["numResults"] != "1" || len(body) != 4 {
				t.Error("Aliyun mapping")
			}
			io.WriteString(w, `{"requestId":"fixture","pageItems":[{"title":"标题","link":"https://news.example.com/doc","snippet":"摘要","publishedTime":"2026-10-21","mainText":"ignore"}]}`)
		default:
			t.Error("unexpected provider URL")
		}
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	transport := server.Client().Transport
	engine := websearch.NewWithTransport(provider, webRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme != "https" {
			t.Error("HTTPS required")
		}
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Error("missing timeout")
		}
		local := req.Clone(req.Context())
		local.Host = req.URL.Host
		local.URL.Host = target.Host
		return transport.RoundTrip(local)
	}), nil)
	values["max_results"] = 1
	for _, name := range []string{"bocha", "aliyun", "bocha"} {
		values["provider"] = name
		got, err := engine.Search(webActor(), websearch.Request{Query: "云栖大会", Count: 20, Freshness: "week", Site: "example.com"})
		if err != nil || !got.Untrusted || got.Warning == "" || len(got.Items) != 1 || got.Items[0] != (websearch.Item{Title: "标题", URL: "https://news.example.com/doc", Snippet: "摘要", PublishedAt: "2026-10-21"}) {
			t.Fatalf("%s search mapping: %+v %v", name, got, err)
		}
	}
}

func TestWebSearchGuardedContent(t *testing.T) {
	p, _ := searchSettings(t)
	reads := 0
	reader := webFixture(func(req *http.Request) (*http.Response, error) {
		reads++
		if req.URL.String() != webTestURL || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("unexpected read or credential forwarding")
		}
		return webResponse(req, "text/html; charset=utf-8", articleHTML()), nil
	})
	engine := websearch.NewWithTransport(p, webRoundTrip(func(req *http.Request) (*http.Response, error) {
		return webResponse(req, "application/json", `{"code":200,"data":{"webPages":{"value":[{"url":"javascript:alert(1)"},{"url":"https://localhost/private"},{"url":"https://169.254.169.254/latest/"},{"url":"`+webTestURL+`","name":"bocha-fixture","snippet":"`+strings.Repeat("𠀀一", 500)+`"},{"url":"`+webTestURL+`"}]}}}`), nil
	}), reader)
	got, err := engine.Search(webActor(), websearch.Request{Query: "测试", IncludeContent: true})
	if err != nil || len(got.Items) != 4 || reads != 1 || !got.Untrusted || !got.Items[0].ContentUnavailable || !got.Items[1].ContentUnavailable || got.Items[3].Content != "" {
		t.Fatalf("read guards: %v %d", err, reads)
	}
	page := got.Items[2]
	if !strings.Contains(page.Content, "中文语义") || strings.Contains(page.Title, "bocha-fixture") || !utf8.ValidString(page.Snippet) || len(page.Snippet) > 1200 {
		t.Fatal("unbounded or unsafe content")
	}
}

func TestWebSearchFailureBoundaries(t *testing.T) {
	p, v := searchSettings(t)
	req := websearch.Request{Query: "中文"}
	for _, tc := range []struct {
		name, body string
		status     int
		want       error
		detail     string
	}{
		{"redirect", "", 302, websearch.ErrProvider, ""}, {"quota", "upstream-private", 429, websearch.ErrRate, ""}, {"status", "upstream-private", 500, websearch.ErrProvider, ""}, {"business", `{"code":401,"message":"invalid api key","extra":"upstream-private"}`, 200, websearch.ErrProvider, "invalid api key"}, {"redacted", `{"code":403,"message":"quota exhausted for bocha-fixture"}`, 200, websearch.ErrProvider, "[redacted]"}, {"malformed", `{"code":200}`, 200, websearch.ErrProvider, ""}, {"overflow", strings.Repeat(" ", 2<<20) + `{"code":200,"data":{"webPages":{"value":[]}}}`, 200, websearch.ErrProvider, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			e := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				res := webResponse(r, "application/json", tc.body)
				res.StatusCode = tc.status
				res.Header.Set("Location", "https://other.test")
				return res, nil
			}), nil)
			_, err := e.Search(webActor(), req)
			if !errors.Is(err, tc.want) || calls != 1 {
				t.Fatalf("expected bounded safe failure, %v, calls=%d", err, calls)
			}
			var pe *websearch.ProviderError
			if errors.As(err, &pe) {
				detail := pe.Detail()
				if strings.Contains(detail, "upstream-private") || strings.Contains(detail, "bocha-fixture") || len(detail) > 300 {
					t.Fatalf("vendor detail leak: %s", detail)
				}
				if tc.detail != "" && !strings.Contains(detail, tc.detail) {
					t.Fatalf("vendor detail %q missing %q", detail, tc.detail)
				}
			} else if tc.detail != "" {
				t.Fatal("expected provider detail")
			}
		})
	}
	calls := 0
	e := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return webResponse(r, "application/json", `{"code":200,"data":{"webPages":{"value":[]}}}`), nil
	}), nil)
	for _, bad := range []websearch.Request{{Query: " "}, {Query: "x", Site: "http://example.org"}, {Query: "x", Site: "10.0.0.1"}, {Query: "x", Count: 21}, {Query: "x", Freshness: "century"}} {
		if _, err := e.Search(webActor(), bad); err != websearch.ErrInvalid {
			t.Fatalf("invalid request: %v", err)
		}
	}
	if _, err := e.Search(context.Background(), req); err != websearch.ErrUnauthorized {
		t.Fatal("no actor accepted")
	}
	for k, bad := range map[string]any{"max_results": 1.1, "timeout_seconds": 61, "provider": "other", "read_provider": "bocha", "bocha_api_key": v["aliyun_api_key"]} {
		before := v[k]
		v[k] = bad
		if _, err := e.Search(webActor(), req); err != websearch.ErrSettings {
			t.Fatalf("bad %s not rejected: %v", k, err)
		}
		v[k] = before
	}
	if calls != 0 {
		t.Fatal("invalid query contacted provider")
	}
	for i := 0; i < 30; i++ {
		if got, err := e.Search(webActor(), req); err != nil || got.Items == nil || len(got.Items) != 0 {
			t.Fatal("empty result handling")
		}
	}
	if _, err := e.Search(webActor(), req); err != websearch.ErrRate || calls != 30 {
		t.Fatal("tenant rate cap not enforced")
	}
	v["timeout_seconds"] = 1
	slow := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, errors.New("private transport data")
	}), nil)
	if _, err := slow.Search(webActor(), req); err != websearch.ErrTimeout {
		t.Fatalf("timeout: %v", err)
	}
}

func TestWebSearchSlotAndWorkflow(t *testing.T) {
	p, v := searchSettings(t)
	delete(v, "bocha_api_key")
	e := websearch.NewWithTransport(p, webRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("missing active key must not fall back")
		return nil, nil
	}), nil)
	ctx := webActor()
	s := slot.New(e)
	registry := aitool.NewRegistry()
	if err := registry.RegisterSlot(s); err != nil {
		t.Fatal(err)
	}
	if err := registry.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	scope := aitool.RuntimeScope{TenantID: "t1", PrincipalID: "u1", Realm: string(auth.RealmTenant), AuthVersion: 1, AgentRunID: "r"}
	d, ok, err := s.Project(ctx, scope, s.Definition())
	if !ok || err != nil || d.SideEffect != aitool.SideEffectPaid || !strings.Contains(string(d.InputSchema), "include_content") || strings.Contains(string(d.InputSchema), "api_key") {
		t.Fatal("search projection")
	}
	if ask, auto := aitool.PermissionAsk.Confirmation(d); !ask || auto {
		t.Fatal("ask mode must confirm paid search")
	}
	for _, mode := range []aitool.PermissionMode{aitool.PermissionAuto, aitool.PermissionFull} {
		if ask, auto := mode.Confirmation(d); ask || !auto {
			t.Fatal("paid search must follow permission mode like other paid tools")
		}
	}
	scope.TenantID = "other"
	if _, ok, _ := s.Project(ctx, scope, d); ok {
		t.Fatal("cross tenant projection")
	}
	for input, category := range map[string]string{`{"query":"测试"}`: "not_configured", `{"query":"测试","api_key":"fake"}`: "invalid_request", `{"query":"测试"} {}`: "invalid_request"} {
		got, err := s.Execute(ctx, aitool.LoadedTool{}, json.RawMessage(input))
		if err != nil || got.Status != "failed" || got.ErrorCategory != category || category == "not_configured" && !strings.Contains(got.Summary, "系统设置-联网搜索") {
			t.Fatalf("slot failure: %+v %v", got, err)
		}
	}
	fresh, _ := searchSettings(t)
	failing := websearch.NewWithTransport(fresh, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		res := webResponse(r, "application/json", `{"code":"403","message":"You do not have enough money or package quota"}`)
		res.StatusCode = http.StatusForbidden
		return res, nil
	}), nil)
	got, err := slot.New(failing).Execute(ctx, aitool.LoadedTool{}, json.RawMessage(`{"query":"测试"}`))
	if err != nil || got.Status != "failed" || got.ErrorCategory != "provider_failed" || !strings.Contains(got.Summary, "You do not have enough money or package quota") {
		t.Fatalf("vendor error passthrough: %+v %v", got, err)
	}
	if err := prompt.LoadDir("../prompts"); err != nil {
		t.Fatal(err)
	}
	contracts, err := ai.NewBuiltinAgentContractRegistry()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range contracts.List() {
		if c.Key == "system.operations" && slices.Contains(c.RequiredToolSelectors, slot.ToolID) {
			found = true
		}
	}
	if !found {
		t.Fatal("search not bound to operations assistant")
	}
	a := app.New(nil, nil, nil, nil)
	if err := a.RegisterCapability(capability.Capability{ID: "ai", Module: "ai"}); err != nil {
		t.Fatal(err)
	}
	if err := slot.Register(a, e); err != nil {
		t.Fatal(err)
	}
	if err := readslot.Register(a, webreader.New()); err != nil {
		t.Fatal(err)
	}
	if err := module.Register(a); err != nil {
		t.Fatal(err)
	}
	catalog, err := a.Actions.Invoke(workflowActor("t1", "*"), "workflow.node_catalog", nil)
	if err != nil {
		t.Fatal(err)
	}
	nodeTypes := catalog.(studio.Catalog).NodeTypes
	if !slices.ContainsFunc(nodeTypes, func(n workflow.NodeType) bool {
		return n.ID == slot.NodeType && strings.Contains(string(n.ConfigSchema), "waive_confirmation") && strings.Contains(string(n.OutputSchema), "untrusted") && strings.Contains(string(n.InputSchema), "搜索词")
	}) {
		t.Fatal("web search absent from editor")
	}
	if !slices.ContainsFunc(nodeTypes, func(n workflow.NodeType) bool {
		return n.ID == readslot.NodeType && strings.Contains(string(n.InputSchema), "网页地址")
	}) {
		t.Fatal("web read input schema absent from editor")
	}
	if err := i18n.LoadDir("../i18n"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ lang, article, help string }{
		{i18n.LangZhCN, "正文提取（默认）", "公开 HTTPS 网页地址。不要包含凭据或签名链接。"},
		{i18n.LangEn, "Article (default)", "Public HTTPS page URL. Never include credentials or signed links."},
	} {
		v, err := a.Actions.Invoke(i18n.WithLang(workflowActor("t1", "*"), tc.lang), "workflow.node_catalog", nil)
		if err != nil {
			t.Fatal(err)
		}
		var mode, urlField map[string]any
		for _, n := range v.(studio.Catalog).NodeTypes {
			if n.ID != readslot.NodeType {
				continue
			}
			var schema struct{ Properties map[string]map[string]any }
			if err := json.Unmarshal(n.InputSchema, &schema); err != nil {
				t.Fatal(err)
			}
			mode, urlField = schema.Properties["mode"], schema.Properties["url"]
		}
		labels, _ := mode["x-ainp-enum-labels"].([]any)
		if len(labels) != 2 || labels[0] != tc.article || urlField["description"] != tc.help {
			t.Fatalf("localized input schema %s: %+v %+v", tc.lang, mode, urlField)
		}
		if _, ok := mode["x-ainp-enum-keys"]; ok {
			t.Fatal("i18n metadata leaked to editor")
		}
	}
	if readAct, ok := a.Actions.Get(readslot.ActionID); !ok || !strings.Contains(string(readAct.Meta.AI.InputSchema), "x-ainp-enum-keys") {
		t.Fatal("model-facing schema must keep raw i18n keys")
	}
	for _, cfg := range []map[string]any{
		{"arguments": map[string]any{"url": "https://example.com/docs", "mode": "article"}},
		{"arguments": map[string]any{"url": "https://example.com/${$nodes/read/url}"}},
		{"mapping": map[string]any{"url": "$input/url"}},
	} {
		if err := a.WorkflowNodes.ValidateConfig(readslot.NodeType, cfg); err != nil {
			t.Fatal("read node config rejected", err)
		}
	}
	if err := a.WorkflowNodes.ValidateConfig(readslot.NodeType, map[string]any{"arguments": map[string]any{"url": "ftp://example.com"}}); err == nil {
		t.Fatal("non-http read url accepted")
	}
	act, ok := a.Actions.Get(slot.ActionID)
	ext, exists := a.WorkflowNodes.Extension(slot.NodeType)
	if !ok || !exists || !ext.Paid || ext.ActionID != slot.ActionID || act.Meta.WorkflowCandidate() || workflow.NodeAllowed(act.Meta, workflow.ExecutionPolicy{AllowWrite: true}) == nil {
		t.Fatal("ordinary workflow action must not inherit paid grant")
	}
	if _, err := a.Actions.Invoke(ctx, slot.ActionID, json.RawMessage(`{"query":"测试"}`)); err == nil {
		t.Fatal("bare action allowed")
	}
	if err := a.WorkflowNodes.ValidateConfig(slot.NodeType, map[string]any{"waive_confirmation": true, "mapping": map[string]any{"query": "$input/query"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.WorkflowNodes.ValidateConfig(slot.NodeType, map[string]any{"waive_confirmation": true, "arguments": map[string]any{"query": "搜索", "provider": "other"}}); err == nil {
		t.Fatal("untrusted config allowed")
	}
}

func TestWebSearchLegacyOverrideInheritsDefaults(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := settings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	cipher, err := credential.NewAESGCMCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{"provider": "bocha"}
	for _, name := range []string{"bocha", "aliyun"} {
		field := name + "_api_key"
		legacy[field], err = cipher.Encrypt(context.Background(), name+"-fixture", setting.SecretAAD("t1", websearch.SettingKey, field, 1))
		if err != nil {
			t.Fatal(err)
		}
	}
	p := setting.NewProvider(a.Settings, searchStore{values: legacy}, cipher)
	eff, err := p.GetFresh(webActor(), "t1", websearch.SettingKey)
	if err != nil || eff.Values["max_results"] != float64(5) || eff.Values["timeout_seconds"] != float64(30) || eff.Values[webreader.ReadProviderKey] != "builtin" || eff.Values[webreader.ReadMaxResponseMiBKey] != float64(webreader.ReadDefaultMiB) {
		t.Fatalf("legacy override must inherit defaults: %+v %v", eff, err)
	}
	engine := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		return webResponse(r, "application/json", searchReply), nil
	}), nil)
	result, err := engine.Search(webActor(), websearch.Request{Query: "云栖大会"})
	if err != nil || len(result.Items) != 1 {
		t.Fatalf("legacy override must search: %+v %v", result, err)
	}
}

type searchAdapterFunc func(context.Context, websearch.Request, string) ([]websearch.Item, error)

func (f searchAdapterFunc) Search(ctx context.Context, r websearch.Request, key string) ([]websearch.Item, error) {
	return f(ctx, r, key)
}

func TestWebSearchAdapterRegistration(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := settings.RegisterExampleSettings(a); err != nil {
		t.Fatal(err)
	}
	def, _ := a.Settings.GetDefinition(websearch.SettingKey)
	def.Fields[0].Options = append(def.Fields[0].Options, setting.FieldOption{Value: "example", Label: "Example"})
	def.Fields = append(def.Fields, setting.Field{Key: "example_api_key", Label: "Example key", Type: setting.FieldSecret})
	registry := setting.NewRegistry()
	category, _ := a.Settings.GetCategory("ai")
	if err := registry.RegisterCategory(category); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDefinition(def); err != nil {
		t.Fatal(err)
	}
	cipher, err := credential.NewAESGCMCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	values := setting.DefaultValues(def)
	values["provider"] = "example"
	values["example_api_key"], err = cipher.Encrypt(webActor(), "example-fixture", setting.SecretAAD("t1", websearch.SettingKey, "example_api_key", 1))
	if err != nil {
		t.Fatal(err)
	}
	engine := websearch.New(setting.NewProvider(registry, searchStore{values: values}, cipher))
	req := websearch.Request{Query: "测试"}
	if _, err := engine.Search(webActor(), req); err != websearch.ErrSettings {
		t.Fatal("unknown adapter accepted")
	}
	adapter := searchAdapterFunc(func(_ context.Context, r websearch.Request, key string) ([]websearch.Item, error) {
		if r.Count != 5 || key != "example-fixture" {
			t.Fatal("wrong adapter configuration")
		}
		return []websearch.Item{{Title: "示例", URL: "https://example.com", Content: "unsolicited"}}, nil
	})
	if err := engine.Register("example", adapter); err != nil {
		t.Fatal(err)
	}
	if engine.Register("example", adapter) == nil || engine.Register("bocha", adapter) == nil || engine.Register("invalid!", adapter) == nil || engine.Register("missing", nil) == nil {
		t.Fatal("registration must fail closed")
	}
	got, err := engine.Search(webActor(), req)
	if err != nil || len(got.Items) != 1 || got.Items[0].Content != "" || !got.Untrusted {
		t.Fatal("adapter bypassed result policy")
	}
}
