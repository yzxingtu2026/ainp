package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/webreader"
	"github.com/yzxingtu2026/ainp/platform/modules/ai/experience/webreading"
)

const renderSwitch = "AINP_WEB_READER_RENDER"
const chromiumPath = "AINP_WEB_READER_CHROMIUM_PATH"

func shellReader(body string) *webreader.Reader {
	return webFixture(func(req *http.Request) (*http.Response, error) {
		return webResponse(req, "text/html; charset=utf-8", body), nil
	})
}

// The executable only records launch flags and optionally hangs before the CDP
// handshake. These lifecycle tests need neither a browser nor network access.
func browserStub(t *testing.T, command string) (string, string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux process fixture")
	}
	dir := t.TempDir()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("AINP_TEST_PARENT_ONLY", "must-not-inherit")
	path := filepath.Join(dir, "browser")
	script := `#!/bin/sh
test -z "$AINP_TEST_PARENT_ONLY" || exit 3
printf '%s\n' "$@" > "$0.$$.args"
` + command + "\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(chromiumPath, path)
	return path, tmp
}

func TestWebReaderRenderLazyAndFailClosed(t *testing.T) {
	path, tmp := browserStub(t, "exit 2")
	request := webreader.Request{URL: webTestURL, Mode: webreader.Full}
	const shell = "<main>Loading...</main><script>secretScript()</script>"
	for _, setting := range []string{"", "0", "typo"} {
		t.Setenv(renderSwitch, setting)
		got, err := shellReader(shell).Read(t.Context(), request)
		if err != nil || !got.Untrusted || !strings.Contains(got.Warning, "Static HTML only") || !strings.Contains(got.Markdown, "Loading") || got.Fallback {
			t.Fatalf("static contract changed: %+v %v", got, err)
		}
	}
	t.Setenv(renderSwitch, "1")
	got, err := shellReader(articleHTML()).Read(t.Context(), request)
	if err != nil || !strings.Contains(got.Markdown, "中文语义") {
		t.Fatalf("static article lost: %v", err)
	}
	for _, address := range []string{"https://127.0.0.1/", "https://[::1]/", "https://10.0.0.2/", "https://169.254.169.254/"} {
		_, err := shellReader(shell).Read(t.Context(), webreader.Request{URL: address})
		var safe *webreader.Error
		if !errors.As(err, &safe) || safe.Category != "unsafe_url" {
			t.Fatalf("unsafe URL admitted: %v", err)
		}
	}
	_, err = shellReader(`<table><tr><td colspan="9999999">x</td></tr></table>`).Read(t.Context(), request)
	if err == nil || !strings.Contains(err.Error(), "response_too_large") {
		t.Fatalf("budget bypass: %v", err)
	}
	if launches, _ := filepath.Glob(path + ".*.args"); len(launches) != 0 {
		t.Fatal("eager or unauthorized launch")
	}
	got, err = shellReader(shell).Read(t.Context(), request)
	if err != nil || !got.Untrusted || !strings.Contains(got.Warning, "did not yield") || !strings.Contains(got.Markdown, "Loading") || strings.Contains(got.Markdown, "secretScript") {
		t.Fatalf("failed rendering lost static fallback: %+v %v", got, err)
	}
	_, err = shellReader("<script>secretScript()</script>").Read(t.Context(), request)
	if err == nil || err.Error() != "web reading failed: empty_content" {
		t.Fatalf("unexpected empty page error: %v", err)
	}
	launches, _ := filepath.Glob(path + ".*.args")
	if len(launches) != 2 {
		t.Fatalf("expected two isolated launches, got %d", len(launches))
	}
	for _, f := range launches {
		raw, err := os.ReadFile(f)
		args := string(raw)
		if err != nil || strings.Contains(args, "--no-sandbox") || strings.Contains(args, "--remote-debugging-port") || strings.Contains(args, webTestURL) {
			t.Fatal("unsafe launch")
		}
		for _, flag := range []string{"--remote-debugging-pipe", "--proxy-bypass-list=<-loopback>", "--host-resolver-rules=MAP * ~NOTFOUND", "--renderer-process-limit=1", "--js-flags=--max-old-space-size=128"} {
			if !strings.Contains(args, flag+"\n") {
				t.Errorf("missing %s", flag)
			}
		}
	}
	assertNoBrowserFiles(t, tmp)
}

func assertNoBrowserFiles(t *testing.T, tmp string) {
	t.Helper()
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("browser work files remaining: %d, err=%v", len(entries), err)
	}
}

func TestWebReaderRenderProcessLimitAndCancellation(t *testing.T) {
	path, tmp := browserStub(t, "exec sleep 60")
	t.Setenv(renderSwitch, "1")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			_, err := shellReader("<main>Loading...</main>").Read(ctx, webreader.Request{URL: webTestURL})
			if err == nil {
				t.Error("cancellation ignored")
			}
		})
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		files, _ := filepath.Glob(path + ".*.args")
		if len(files) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	wg.Wait()
	files, _ := filepath.Glob(path + ".*.args")
	if len(files) != 2 || time.Now().After(deadline) {
		t.Fatalf("expected two launches and prompt termination, got %d", len(files))
	}
	assertNoBrowserFiles(t, tmp)
}

func browserTempDir(t *testing.T) string {
	t.Helper()
	// Chromium creates its process singleton socket under TMPDIR and Unix
	// socket paths are capped at 107 bytes, so keep the test TMPDIR short.
	dir, err := os.MkdirTemp("/tmp", "ainp-b-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func requireWebBrowser(t *testing.T) {
	t.Helper()
	if os.Getenv("AINP_TEST_WEB_READER_BROWSER") != "1" {
		t.Skip("set AINP_TEST_WEB_READER_BROWSER=1 with a sandboxed Chromium installation")
	}
	t.Setenv(renderSwitch, "1")
}

const spaHTML = `<!doctype html><meta charset=utf-8><title>动态资料</title>
<main id="app"></main><script src="/app.js"></script>`

const spaScript = `(async () => {
	const text = await (await fetch('/data', {headers: {'X-Page-Header':'discard'}})).text();
	document.getElementById('app').innerHTML = '<table><tr><th>参数</th></tr><tr><td>' + text +
		'</td></tr></table><p hidden>hidden-sentinel</p><p>' + '动态正文'.repeat(5000) + '</p>';
})()`

func spaResponse(req *http.Request) *http.Response {
	switch req.URL.Path {
	case "/app.js":
		return webResponse(req, "text/javascript; charset=utf-8", spaScript)
	case "/data":
		return webResponse(req, "text/plain; charset=utf-8", "动态单元格")
	default:
		return webResponse(req, "text/html; charset=utf-8", spaHTML)
	}
}

func TestWebReaderBrowserSPA(t *testing.T) {
	requireWebBrowser(t)
	tmp := browserTempDir(t)
	t.Setenv("TMPDIR", tmp)
	var requests atomic.Int32
	reader := webFixture(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		if req.URL.Host != "93.184.216.34" || req.Method != "GET" || req.Header.Get("X-Page-Header") != "" || req.Header.Get("Cookie") != "" || req.Header.Get("Referer") != "" || req.Header.Get("Authorization") != "" {
			t.Error("untrusted request forwarded")
		}
		resp := spaResponse(req)
		resp.Header.Set("Set-Cookie", "secret=sentinel")
		return resp, nil
	})
	slot := webreading.New(reader)
	result, err := slot.Execute(webActor(), aitool.LoadedTool{}, json.RawMessage(`{"url":"`+webTestURL+`","mode":"full"}`))
	if err != nil || result.Status != "completed" || requests.Load() != 3 {
		t.Fatalf("SPA not loaded: %+v %v requests=%d", result, err, requests.Load())
	}
	page := result.Data.(webreader.Result)
	if !page.Fallback || !page.Untrusted || !page.Truncated || page.Mode != "full" || page.Title != "动态资料" || !strings.Contains(page.Warning, "JavaScript rendered") || !strings.HasPrefix(page.Markdown, "UNTRUSTED WEB REFERENCE") || !strings.Contains(page.Markdown, "| 动态单元格") || strings.Contains(page.Markdown, "hidden-sentinel") || len(page.Markdown) > webreader.MaxMarkdownBytes {
		t.Fatalf("incorrect rendered result: bytes=%d fallback=%v title=%q", len(page.Markdown), page.Fallback, page.Title)
	}
	assertNoBrowserFiles(t, tmp)
}

func TestWebReaderBrowserIsolation(t *testing.T) {
	requireWebBrowser(t)
	tmp := browserTempDir(t)
	t.Setenv("TMPDIR", tmp)
	const doc = `<main id="app">Loading</main><script>
	(async () => {
		const link = document.createElement('a');
		link.download = 'forbidden.txt'; link.href = URL.createObjectURL(new Blob(['download'])); link.click();
		const attempts = await Promise.allSettled([
			fetch('https://127.0.0.1/'),fetch('https://10.0.0.1/'),fetch('/redirect'),
			fetch('/private?token=forbidden'),fetch('/write', {method:'POST'}), fetch('/large')
		]);
		const clean = !localStorage.getItem('seen') && !document.cookie && attempts.every(a => a.status === 'rejected');
		localStorage.setItem('seen','1');
		document.getElementById('app').textContent = clean ? 'isolated '.repeat(30) : 'failed';
	})();
	</script>`
	for range 2 {
		var requests atomic.Int32
		r := webFixture(func(req *http.Request) (*http.Response, error) {
			requests.Add(1)
			switch req.URL.Path {
			case "/docs/index":
				return webResponse(req, "text/html", doc), nil
			case "/redirect":
				resp := webResponse(req, "text/plain", "")
				resp.StatusCode = 302
				resp.Header.Set("Location", "https://169.254.169.254/")
				return resp, nil
			case "/large":
				return webResponse(req, "text/plain", strings.Repeat("a", 4<<20+1)), nil
			default:
				t.Error("unsafe browser request reached transport")
				return nil, errors.New("unexpected request")
			}
		})
		page, err := r.Read(t.Context(), webreader.Request{URL: webTestURL})
		if err != nil || !strings.Contains(page.Markdown, "isolated") || requests.Load() != 3 {
			t.Fatalf("isolation check failed: %v requests=%d", err, requests.Load())
		}
		assertNoBrowserFiles(t, tmp)
	}
}

func TestWebReaderBrowserTimeout(t *testing.T) {
	requireWebBrowser(t)
	tmp := browserTempDir(t)
	t.Setenv("TMPDIR", tmp)
	r := shellReader("<p>Waiting</p><script>while(true){}</script>")
	started := time.Now()
	got, err := r.Read(t.Context(), webreader.Request{URL: webTestURL})
	elapsed := time.Since(started)
	if err != nil || elapsed < 11*time.Second || elapsed > 16*time.Second || !strings.Contains(got.Markdown, "Waiting") || !strings.Contains(got.Warning, "did not yield") {
		t.Fatalf("hung page did not time out and retain static data: elapsed=%s err=%v", elapsed, err)
	}
	assertNoBrowserFiles(t, tmp)
}

func TestWebReaderBrowserLiveQuotes(t *testing.T) {
	requireWebBrowser(t)
	if os.Getenv("AINP_TEST_WEB_READER_LIVE") != "1" {
		t.Skip("set AINP_TEST_WEB_READER_LIVE=1 for the public JavaScript page")
	}
	req := webreader.Request{URL: "https://quotes.toscrape.com/js/", Mode: webreader.Full}
	const quote = "The world as we have created it"
	t.Setenv(renderSwitch, "0")
	static, err := webreader.New().Read(t.Context(), req)
	if err != nil || strings.Contains(static.Markdown, quote) {
		t.Fatalf("public page is no longer a usable static-shell control: %v", err)
	}
	t.Setenv(renderSwitch, "1")
	page, err := webreader.New().Read(t.Context(), req)
	if err != nil || !page.Fallback || !page.Untrusted || !strings.Contains(page.Markdown, quote) || !strings.Contains(page.Warning, "JavaScript rendered") {
		t.Fatalf("public JavaScript content missing: bytes=%d err=%v", len(page.Markdown), err)
	}
}
