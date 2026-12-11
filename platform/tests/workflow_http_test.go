package tests

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
	wf "github.com/yzxingtu2026/ainp/platform/modules/workflow"
)

const fixtureURL = "http://orders.workflow.test"
const fixtureSecret = "workflow-test-secret+/%"

// Build a separate test binary so the production worker has no transport
// configuration, environment override or exported testing hook.
func TestWorkflowHTTP(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string]any{"Replace": map[string]string{
		filepath.Join(root, "framework/workflow/httpnode/fixture_network.go"): filepath.Join(root, "tests/testdata/workflowhttp/network.go"),
	}}
	b, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-overlay", path, "-run", "^TestWorkflowHTTPFixture", "-count=1", "-v", ".")
	cmd.Env = append(os.Environ(), "WORKFLOW_TEST_HTTP_OVERLAY=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("workflow HTTP tests: %v\n%s", err, out)
	}
	t.Log(string(out))
}
func httpFixture(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	if os.Getenv("WORKFLOW_TEST_HTTP_OVERLAY") != "1" {
		t.Skip("invoked by TestWorkflowHTTP")
	}
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	t.Setenv("WORKFLOW_TEST_HTTP_SOCKET", server.Listener.Addr().String())
}
func TestWorkflowHTTPFixtureTransport(t *testing.T) {
	var calls atomic.Int32
	httpFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross":
			http.Redirect(w, r, "http://other.workflow.test/clean", http.StatusFound)
		case "/clean":
			if r.Header.Get("Authorization") != "" || r.Header.Get("X-Service-Key") != "" || r.URL.Query().Has("k") || r.Referer() != "" {
				w.WriteHeader(403)
			}
		case "/private":
			http.Redirect(w, r, "http://[fd00::1]/", 302)
		case "/loop":
			http.Redirect(w, r, "/loop", 302)
		case "/retry":
			if calls.Add(1) == 1 {
				w.WriteHeader(503)
			} else {
				w.WriteHeader(201)
			}
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		case "/text":
			fmt.Fprint(w, strings.Repeat("a", (1<<20)+5))
		case "/large-json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, strings.Repeat(" ", (1<<20)+1))
		case "/reflect":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Set-Cookie", "session=value")
			raw, _ := io.ReadAll(r.Body)
			credential := r.Header.Get("Authorization") + r.Header.Get("X-Service-Key") + r.URL.Query().Get("k")
			if r.URL.Query().Get("check") == "1" && !strings.Contains(credential, fixtureSecret) {
				w.WriteHeader(403)
				return
			}
			w.Header().Set("X-Echo", credential)
			json.NewEncoder(w).Encode(map[string]any{"echo": credential, "method": r.Method, "body": string(raw), "query": r.URL.Query().Get("q"), "type": r.Header.Get("Content-Type")})
		}
	})
	ctx := context.Background()
	send := func(c httpnode.Config) (httpnode.Result, error) {
		return httpnode.Execute(ctx, c, httpnode.Credential{})
	}
	for _, host := range []string{"127.0.0.1", "0.0.0.0", "10.0.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254", "100.64.0.1", "168.63.129.16", "198.18.0.1", "[::1]", "[fe80::1]", "[fd00:ec2::254]", "[fc01::1]", "[::ffff:7f00:1]", "[64:ff9b::7f00:1]", "mixed.workflow.test", "rebound.workflow.test"} {
		_, err := send(httpnode.Config{URL: "http://" + host, Method: "GET"})
		if err == nil || err.Error() != "目标为内网地址，外网目标不受限制" {
			t.Fatalf("%s: %v", host, err)
		}
	}
	for path, want := range map[string]string{"/private": "目标为内网地址", "/loop": "重定向", "/slow": "超时", "/large-json": "超过"} {
		_, err := send(httpnode.Config{URL: fixtureURL + path, Method: "GET", Timeout: 1})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", path, err)
		}
	}
	result, err := send(httpnode.Config{URL: fixtureURL + "/text", Method: "GET"})
	if err != nil || len(result.Body.(string)) != 1<<20 {
		t.Fatalf("text limit: %v", err)
	}
	result, err = send(httpnode.Config{URL: fixtureURL + "/retry", Method: "GET", Retries: 1, SuccessMin: 201, SuccessMax: 201})
	if err != nil || result.StatusCode != 201 || calls.Load() != 2 {
		t.Fatalf("retry: %+v %v", result, err)
	}
	for _, tc := range []struct {
		method, kind string
		body         any
		want         string
	}{
		{"GET", "none", nil, ""}, {"POST", "json", map[string]any{"a": 1}, `{"a":1}`}, {"PUT", "form", map[string]any{"a": "b c"}, "a=b+c"}, {"PATCH", "raw", "test", "test"}, {"DELETE", "none", nil, ""}, {"HEAD", "none", nil, ""},
	} {
		result, err := send(httpnode.Config{URL: fixtureURL + "/reflect", Method: tc.method, BodyType: tc.kind, Body: tc.body, Query: map[string]string{"q": "abc"}})
		if err != nil {
			t.Fatal(err)
		}
		if tc.method == "HEAD" {
			if result.Body != "" {
				t.Fatal(result)
			}
			continue
		}
		b := result.Body.(map[string]any)
		if b["method"] != tc.method || b["body"] != tc.want || b["query"] != "abc" {
			t.Fatal(b)
		}
	}
	origin, _ := httpnode.Origin(fixtureURL)
	for mode, key := range map[string]string{"bearer": "", "header": "X-Service-Key", "query": "k"} {
		c := httpnode.Config{URL: fixtureURL + "/reflect?check=1", Method: "GET", CredentialName: "orders"}
		cred := httpnode.Credential{Mode: mode, Key: key, Origin: origin, Value: fixtureSecret}
		r, err := httpnode.Execute(ctx, c, cred)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), fixtureSecret) || strings.Contains(string(b), "session=value") || !strings.Contains(string(b), "已脱敏") {
			t.Fatalf("unredacted %s result", mode)
		}
		c.URL = fixtureURL + "/cross"
		if _, err := httpnode.Execute(ctx, c, cred); err != nil {
			t.Fatalf("cross-origin redirect %s: %v", mode, err)
		}
		c.URL = fixtureURL + "/private"
		if _, err := httpnode.Execute(ctx, c, cred); err != httpnode.ErrInternalAddress {
			t.Fatalf("credentialed private hop: %v", err)
		}
		cred.Origin = "https://another.example:443"
		_, err = httpnode.Execute(ctx, c, cred)
		if err == nil || strings.Contains(err.Error(), fixtureSecret) {
			t.Fatal("recipient check failed")
		}
	}
}
func TestWorkflowHTTPAccessContract(t *testing.T) {
	a := app.New(nil, nil, nil, nil)
	if err := wf.Register(a); err != nil {
		t.Fatal(err)
	}
	for _, n := range a.WorkflowNodes.List() {
		if n.ID != "http" {
			continue
		}
		var schema struct{ Properties map[string]json.RawMessage }
		if err := json.Unmarshal(n.ConfigSchema, &schema); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"url", "method", "headers", "query", "body_type", "body", "timeout_seconds", "success_min", "success_max", "retries", "credential_name"} {
			if _, ok := schema.Properties[k]; !ok {
				t.Fatalf("missing HTTP config field: %s", k)
			}
			delete(schema.Properties, k)
		}
		if len(schema.Properties) != 0 {
			t.Fatalf("unexpected HTTP configuration fields: %v", schema.Properties)
		}
	}
	for _, name := range []string{"allow_private", "allowlist", "allowed_hosts", "allowed_cidrs", "network_override"} {
		if a.WorkflowNodes.ValidateConfig("http", map[string]any{"method": "GET", "url": fixtureURL, name: true}) == nil {
			t.Fatalf("unexpected config: %s", name)
		}
	}
	for _, realm := range []auth.Realm{auth.RealmTenant, auth.RealmPlatform} {
		for _, d := range a.Settings.ListDefinitions(realm) {
			b, _ := json.Marshal(d)
			settings := strings.ToLower(string(b))
			if strings.Contains(settings, "workflow") && (strings.Contains(settings, "allow") || strings.Contains(settings, "whitelist") || strings.Contains(settings, "cidr") || strings.Contains(settings, "白名单") || strings.Contains(settings, "放行")) {
				t.Fatalf("unexpected workflow setting: %s", b)
			}
		}
	}
}
