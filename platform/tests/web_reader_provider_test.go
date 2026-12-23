package tests

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yzxingtu2026/ainp/platform/framework/action"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/capability"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	"github.com/yzxingtu2026/ainp/platform/framework/websearch"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/webreading"
)

const readPageReply = `{"data":{"metadata":{"title":"测试页","author":"作者","description":"简介"},"markdown":"阿里云正文","html":"discard","links":["discard"]}}`

func TestWebReaderReadPageTLS(t *testing.T) {
	for _, tc := range []struct {
		name, mode, basic string
		paths             []string
	}{
		{"article", "", readPageReply, []string{"basic"}},
		{"full", "full", "", []string{"scrape"}},
		{"empty", "article", `{"data":{"markdown":"  ","text":"not markdown"}}`, []string{"basic", "scrape"}},
		{"failure", "article", "error", []string{"basic", "scrape"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.TLS == nil || r.Method != "POST" || r.Host != "cloud-iqs.aliyuncs.com" || r.Header.Get("X-API-Key") != "aliyun-fixture" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Content-Type") != "application/json" || r.URL.RawQuery != "" {
					t.Error("wrong ReadPage transport")
				}
				tier := strings.TrimPrefix(r.URL.Path, "/readpage/")
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				mode := "article"
				if tc.mode == "full" {
					mode = "normal"
				}
				readability, _ := body["readability"].(map[string]any)
				formats, _ := body["formats"].([]any)
				timeout, _ := body["pageTimeout"].(float64)
				if len(body) != 5 || body["url"] != webTestURL+"?q=1" || len(formats) != 1 || formats[0] != "markdown" || readability["readabilityMode"] != mode || timeout <= 0 || timeout > 60000 || body["maxAge"] != float64(0) {
					t.Error("wrong ReadPage parameters")
				}
				if tier == "basic" {
					if tc.basic == "error" {
						w.WriteHeader(503)
					}
					io.WriteString(w, tc.basic)
					return
				}
				io.WriteString(w, readPageReply)
			}))
			defer server.Close()
			target, _ := url.Parse(server.URL)
			reader := webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Scheme != "https" {
					t.Fatal("non TLS endpoint")
				}
				paths = append(paths, strings.TrimPrefix(r.URL.Path, "/readpage/"))
				local := r.Clone(r.Context())
				local.Host = r.URL.Host
				local.URL.Host = target.Host
				return server.Client().Transport.RoundTrip(local)
			}))
			got, err := reader.Read(t.Context(), webreader.Request{URL: webTestURL + "?q=1#private", Mode: tc.mode}, "aliyun-fixture")
			if err != nil || !slices.Equal(paths, tc.paths) || got.Fallback != (len(paths) == 2) || !got.Untrusted || got.URL != webTestURL || got.Byline != "作者" || got.Title != "测试页" || got.Excerpt != "简介" || got.Warning == "" || !strings.HasPrefix(got.Markdown, "UNTRUSTED WEB REFERENCE") || !strings.Contains(got.Markdown, "阿里云正文") || strings.Contains(got.Markdown, "discard") || (got.Mode == "full") != (tc.mode == "full") {
				t.Fatalf("mapping or tier selection: %v %v", paths, err)
			}
		})
	}
}

func TestWebReaderReadPageErrors(t *testing.T) {
	for code, category := range map[string]string{"ReadPage.SecurityRestrict": "unsafe_url", "ReadPage.RequestTimeout": "fetch_failed", "ReadPage.RateLimitByDomain": "http_status", "Retrieval.NotActivate": "http_status", "Retrieval.NotAuthorised": "http_status", "Throttling.User": "http_status", "Retrieval.ServiceBusy": "fetch_failed", "InvalidParameter": "invalid_request"} {
		t.Run(code, func(t *testing.T) {
			reader := webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
				res := webResponse(r, "application/json", `{"code":"`+code+`","message":"invalid aliyun-fixture\n`+strings.Repeat("中", 300)+`","extra":"private-body"}`)
				if code != "InvalidParameter" {
					res.StatusCode = 403
				}
				return res, nil
			}))
			_, err := reader.Read(t.Context(), webreader.Request{URL: webTestURL, Mode: "full"}, "aliyun-fixture")
			var safe *webreader.Error
			if !errors.As(err, &safe) || safe.Category != category || strings.Contains(err.Error(), code) || !strings.Contains(safe.Detail, code) || !strings.Contains(safe.Detail, "[redacted]") || strings.Contains(safe.Detail, "fixture") || strings.Contains(safe.Detail, "private-body") || strings.Contains(safe.Detail, "\n") || len(safe.Detail) > 265 || !utf8.ValidString(safe.Detail) {
				t.Fatal("unsafe or misclassified provider detail")
			}
		})
	}
	calls := 0
	reader := webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		res := webResponse(r, "application/json", readPageReply)
		switch calls {
		case 1:
			res.StatusCode = 302
			res.Header.Set("Location", "https://example.org/redirect")
		case 2:
			res.ContentLength = webreader.MaxResponseBytes + 1
		default:
			res = webResponse(r, "application/json", `{"data":{"metadata":{"title":"aliyun-fixture"},"markdown":"aliyun-fixture`+strings.Repeat("中", 5000)+`"}}`)
		}
		return res, nil
	}))
	for i, category := range []string{"http_status", "response_too_large"} {
		_, err := reader.Read(t.Context(), webreader.Request{URL: webTestURL, Mode: "full"}, "aliyun-fixture")
		var safe *webreader.Error
		if !errors.As(err, &safe) || safe.Category != category || calls != i+1 {
			t.Fatal("redirect or response size limit")
		}
	}
	got, err := reader.Read(t.Context(), webreader.Request{URL: webTestURL}, "aliyun-fixture")
	if err != nil || !utf8.ValidString(got.Markdown) || strings.Contains(got.Markdown+got.Title, "fixture") {
		t.Fatal("unsafe result")
	}
}

func TestWebReaderRoutingAndAuthorization(t *testing.T) {
	p, v := searchSettings(t)
	ctx := webActor()
	local, remote := 0, 0
	builtin := webFixture(func(r *http.Request) (*http.Response, error) {
		local++
		if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("credential sent to page")
		}
		return webResponse(r, "text/html; charset=utf-8", articleHTML()), nil
	})
	fail := false
	router := webreader.NewRouterWithAliyun(p, builtin, webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
		remote++
		if r.Header.Get("X-API-Key") != "aliyun-fixture" {
			t.Fatal("wrong reader secret")
		}
		if fail {
			return nil, errors.New("private failure")
		}
		return webResponse(r, "application/json", readPageReply), nil
	})))
	slot := webreading.New(router)
	scope := aitool.RuntimeScope{TenantID: "t1", PrincipalID: "u1", Realm: "tenant", AuthVersion: 1, AgentRunID: "r"}
	project := func() aitool.Definition {
		d, ok, err := slot.Project(ctx, scope, slot.Definition())
		if !ok || err != nil {
			t.Fatal("projection failed")
		}
		return d
	}
	a := app.New(nil, nil, nil, nil)
	if err := a.RegisterCapability(capability.Capability{ID: "ai", Module: "ai"}); err != nil {
		t.Fatal(err)
	}
	if err := webreading.Register(a, router); err != nil {
		t.Fatal(err)
	}
	ext, ok := a.WorkflowNodes.Extension(webreading.NodeType)
	act, exists := a.Actions.Get(webreading.ActionID)
	if !ok || !exists || !ext.Paid || ext.RequiresPayment == nil || ext.RequiresPayment(ctx) || !ext.HasRequiredConsent(ctx, workflow.Node{}) || action.RunSafe(act.Meta) || workflow.NodeAllowed(act.Meta, workflow.ExecutionPolicy{AllowWrite: true}) == nil {
		t.Fatal("workflow policy")
	}
	args := json.RawMessage(`{"url":"` + webTestURL + `"}`)
	free := project()
	if ask, auto := aitool.PermissionAsk.Confirmation(free); ask || auto || free.SideEffect != "read" {
		t.Fatal("builtin should remain free")
	}
	delete(v, "read_provider")
	if _, err := a.Actions.Invoke(ctx, webreading.ActionID, args); err != nil || local != 1 {
		t.Fatal("legacy setting must read locally")
	}
	search := websearch.NewWithTransport(p, webRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer bocha-fixture" || r.Header.Get("X-API-Key") != "" {
			t.Fatal("wrong search secret")
		}
		return webResponse(r, "application/json", strings.Replace(searchReply, "https://example.com/info", webTestURL, 1)), nil
	}), router)
	if _, err := search.Search(ctx, websearch.Request{Query: "legacy"}); err != nil {
		t.Fatal(err)
	}
	v["read_provider"] = "aliyun"
	if !ext.RequiresPayment(ctx) || ext.HasRequiredConsent(ctx, workflow.Node{}) || !ext.HasRequiredConsent(ctx, workflow.Node{Config: map[string]any{"waive_confirmation": true}}) {
		t.Fatal("paid publication gate missing")
	}
	if _, err := a.Actions.Invoke(ctx, webreading.ActionID, args); err == nil {
		t.Fatal("bare action allowed")
	}
	if err := a.WorkflowNodes.ValidateConfig(webreading.NodeType, map[string]any{"waive_confirmation": true}); err != nil {
		t.Fatal(err)
	}
	if stale, _ := slot.Execute(ctx, aitool.LoadedTool{Definition: free}, args); stale.ErrorCategory != "authorization_changed" || remote != 0 {
		t.Fatal("stale free projection upgraded without consent")
	}
	paid := project()
	for _, mode := range []aitool.PermissionMode{aitool.PermissionAsk, aitool.PermissionAuto, aitool.PermissionFull} {
		ask, auto := mode.Confirmation(paid)
		if paid.SideEffect != "paid" || !paid.RequiresConfirmation || ask != (mode == aitool.PermissionAsk) || ask == auto {
			t.Fatal("paid confirmation mode", mode)
		}
	}
	for _, bad := range []string{"https://127.0.0.1", "https://169.254.169.254", "https://10.0.0.2", "https://user:pass@93.184.216.34", "http://93.184.216.34", webTestURL + "?sig=x", webTestURL + "?X-Amz-Signature=x", webTestURL + "?bad=%zz", webTestURL + "?%74oken=x"} {
		_, err := router.Read(ctx, webreader.Request{URL: bad})
		var safe *webreader.Error
		if !errors.As(err, &safe) || safe.Category != "unsafe_url" || remote != 0 || local != 1 {
			t.Fatal("unsafe URL disclosed")
		}
	}
	result, err := slot.Execute(ctx, aitool.LoadedTool{Definition: paid}, args)
	if err != nil || result.Status != "completed" || remote != 1 {
		t.Fatal("authorized read failed")
	}
	found, err := search.Search(ctx, websearch.Request{Query: "测试", IncludeContent: true})
	if err != nil || len(found.Items) != 1 || !found.Untrusted || !strings.Contains(found.Items[0].Content, "阿里云正文") || remote != 2 {
		t.Fatal("search did not use same reader")
	}
	other := *auth.MustFromContext(ctx)
	other.TenantID = "t2"
	req := webreader.Request{URL: webTestURL}
	if _, err := router.Read(auth.WithContext(ctx, &other), req); err != nil || remote != 2 || local != 2 {
		t.Fatal("cross tenant settings leak")
	}
	fail = true
	if page, err := router.Read(ctx, req); err != nil || !page.Untrusted || !page.Fallback || !strings.Contains(page.Markdown, "中文语义") || remote != 4 || local != 3 {
		t.Fatal("provider failure fallback")
	}
	delete(v, "aliyun_api_key")
	if page, err := router.Read(ctx, req); err != nil || !page.Fallback || remote != 4 || local != 4 || !ext.RequiresPayment(ctx) {
		t.Fatal("missing key fallback or authorization")
	}
	v["read_provider"] = "builtin"
	if project().RequiresConfirmation || ext.RequiresPayment(ctx) {
		t.Fatal("stale paid settings")
	}
}

func TestWebReaderSettingVisibility(t *testing.T) {
	p, v := searchSettings(t)
	eff, err := p.GetFresh(webActor(), "t1", websearch.SettingKey)
	if err != nil {
		t.Fatal(err)
	}
	def := eff.Definition
	if _, err := p.FreshSelect(webActor(), "t1", websearch.SettingKey, "aliyun_api_key"); err == nil {
		t.Fatal("secret exposed as selector")
	}
	v["aliyun_api_key"] = "unavailable"
	v["read_provider"] = "aliyun"
	if !webreader.NewRouter(p, nil).RequiresPayment(webActor()) {
		t.Fatal("selection must survive unavailable key")
	}
	for _, field := range def.Fields {
		if field.Key == "read_provider" && (field.Type != setting.FieldSelect || len(field.Options) != 2 || field.Options[0].Value != "builtin" || field.Options[1].Value != "aliyun") {
			t.Fatal("unsupported reader")
		}
		if field.Key == webreader.ReadMaxResponseBytesKey && (field.Type != setting.FieldNumber || field.Default != float64(webreader.MaxResponseBytes) || field.Min == nil || *field.Min != float64(webreader.MinResponseBytes) || field.Max == nil || *field.Max != float64(webreader.ResponseBytesCeiling)) {
			t.Fatal("response limit field contract")
		}
	}
	for _, s := range []string{"bocha", "aliyun"} {
		for _, r := range []string{"builtin", "aliyun"} {
			v["provider"], v["read_provider"] = s, r
			if !setting.IsFieldVisible(def, v, "read_provider") || setting.IsFieldVisible(def, v, "bocha_api_key") != (s == "bocha") || setting.IsFieldVisible(def, v, "aliyun_api_key") != (s == "aliyun" || r == "aliyun") {
				t.Fatal("incorrect key visibility", s, r)
			}
		}
	}
}

func TestWebReaderResponseLimitSetting(t *testing.T) {
	p, v := searchSettings(t)
	ctx := webActor()
	big := "<html><body><p>" + strings.Repeat("中文", 400000) + "</p></body></html>"
	router := webreader.NewRouterWithAliyun(p, webFixture(func(r *http.Request) (*http.Response, error) {
		return webResponse(r, "text/html; charset=utf-8", big), nil
	}), webreader.NewAliyunReader(nil))
	v["read_provider"] = "builtin"
	v[webreader.ReadMaxResponseBytesKey] = float64(webreader.MinResponseBytes)
	_, err := router.Read(ctx, webreader.Request{URL: webTestURL})
	var safe *webreader.Error
	if !errors.As(err, &safe) || safe.Category != "response_too_large" {
		t.Fatalf("configured cap not enforced: %v", err)
	}
	v[webreader.ReadMaxResponseBytesKey] = float64(webreader.MaxResponseBytes)
	got, err := router.Read(ctx, webreader.Request{URL: webTestURL, Mode: "full"})
	if err != nil || got.Truncated || !strings.Contains(got.Markdown, strings.Repeat("中文", 400000)) {
		t.Fatalf("full content clipped at default cap: %d %v", len(got.Markdown), err)
	}
}

func TestWebReaderFailureSummary(t *testing.T) {
	p, v := searchSettings(t)
	v["read_provider"] = "aliyun"
	service := webreader.NewRouterWithAliyun(p, webFixture(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("private network failure")
	}), webreader.NewAliyunReader(webRoundTrip(func(r *http.Request) (*http.Response, error) {
		res := webResponse(r, "application/json", `{"code":"Retrieval.NotActivate","msg":"quota for aliyun-fixture","trace":"private"}`)
		res.StatusCode = 403
		return res, nil
	})))
	loaded := aitool.LoadedTool{Definition: aitool.Definition{SideEffect: aitool.SideEffectPaid, RequiresConfirmation: true}}
	result, err := webreading.New(service).Execute(webActor(), loaded, json.RawMessage(`{"url":"`+webTestURL+`"}`))
	if err != nil || result.Status != "failed" || result.ErrorCategory != "http_status" || !strings.Contains(result.Summary, "HTTP 403 code=Retrieval.NotActivate message=quota for [redacted]") || strings.Contains(result.Summary, "fixture") || strings.Contains(result.Summary, "private") {
		t.Fatal("unexpected failure summary")
	}
}
