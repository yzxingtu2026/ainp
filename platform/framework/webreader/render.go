package webreader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

const minBodyRunes = 160

// Slot, workflow and downstream readers share a process limit. Recycle the
// process itself after every lease so no cookies, workers or cache cross reads.
var browserSlots = sync.OnceValue(func() chan struct{} { return make(chan struct{}, 2) })

func (r *Reader) readWithFallback(ctx context.Context, u *url.URL, body []byte, headers http.Header, mode string) (Result, error) {
	var shell bool
	static, err := extract(ctx, body, headers.Get("Content-Type"), u, mode, &shell)
	var safe *Error
	if err != nil {
		if !errors.As(err, &safe) || (safe.Category != "empty_content" && safe.Category != "extraction_failed") {
			return Result{}, err
		}
	} else if !shell {
		return static, nil
	}
	if guardErr := validateURL(ctx, u.String()); guardErr != nil {
		return Result{}, guardErr
	}
	html, renderErr := r.renderPage(ctx, u.String(), body, headers)
	if renderErr == nil {
		// CDP serializes the DOM in UTF-8 even if the source declared GBK.
		rendered, extractErr := extract(ctx, []byte(html), "text/html; charset=utf-8", u, mode, nil)
		if extractErr == nil && rendered.Markdown != static.Markdown {
			rendered.Fallback = true
			rendered.Warning = trustWarning + " JavaScript rendered in an isolated browser; content may be incomplete."
			return rendered, nil
		}
		renderErr = extractErr
	}
	if renderErr != nil {
		// Never log browser errors, profile paths, URLs or DevTools payloads.
		logging.Warn(ctx, "web rendering unavailable", "timeout", errors.Is(renderErr, context.DeadlineExceeded))
	}
	if err == nil {
		static.Warning = trustWarning + " Static HTML only; JavaScript rendering did not yield additional content."
	}
	return static, err
}

func (r *Reader) renderPage(parent context.Context, address string, body []byte, headers http.Header) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	slots := browserSlots()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if !filepath.IsAbs(r.chromium) {
		return "", failure("invalid_request")
	}
	home, err := os.MkdirTemp("", "ainp-reader-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(home); err != nil {
			logging.Warn(parent, "web browser temporary home cleanup failed")
		}
	}()
	// Use a pipe, never a DevTools listener. The allocator owns an ephemeral
	// user-data-dir, kills Chromium on cancellation and waits for profile cleanup.
	// Explicit false suppresses chromedp's automatic --no-sandbox under root.
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(r.chromium), chromedp.NoInheritEnv,
		chromedp.Env("HOME="+home, "TMPDIR="+home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8"),
		chromedp.Flag("no-sandbox", false), chromedp.Flag("disable-popup-blocking", false),
		chromedp.Flag("disable-dev-shm-usage", false), chromedp.Flag("disable-quic", true),
		chromedp.Flag("disable-gpu", true), chromedp.Flag("renderer-process-limit", "1"),
		chromedp.Flag("js-flags", "--max-old-space-size=128"),
		chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"),
		// No direct browser egress, including implicit localhost proxy bypass.
		// Only Fetch.fulfillRequest below can supply external resources.
		chromedp.Flag("proxy-server", "http://blocked.invalid:1"),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
	)
	alloc, release := chromedp.NewExecAllocator(ctx, opts...)
	defer release()
	quiet := func(string, ...any) {}
	tab, closeTab := chromedp.NewContext(alloc, chromedp.WithLogf(quiet), chromedp.WithErrorf(quiet))
	defer closeTab()
	if _, err := chromedp.CallBrowser(tab, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorDeny}); err != nil {
		return "", err
	}
	if _, err := chromedp.Call(tab, fetch.Enable, fetch.EnableParams{}); err != nil {
		return "", err
	}
	stop := r.intercept(tab, cancel, body, headers)
	defer stop()
	if err := chromedp.Do(tab, chromedp.Navigate(address)); err != nil {
		return "", err
	}
	return snapshot(tab)
}

func snapshot(ctx context.Context) (string, error) {
	tree, err := chromedp.Call(ctx, page.GetFrameTree, cdp.Empty{})
	if err != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
		return "", failure("extraction_failed")
	}
	world, err := chromedp.Call(ctx, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{FrameID: tree.FrameTree.Frame.ID})
	if err != nil {
		return "", err
	}
	// A page cannot replace the isolated world's DOM getters or byte counter.
	// Wait for async mounts and a quiet interval, with a cap for live tickers.
	script := fmt.Sprintf(`new Promise(resolve => {
		let last = "", quiet = 0, tick = 0;
		const timer = setInterval(() => {
			const text = document.body?.innerText.trim() || "";
			quiet = text === last ? quiet + 1 : 0;
			last = text;
			if (++tick < 25 && (text.length < %[2]d || quiet < 4)) return;
			clearInterval(timer);
			const html = document.documentElement.outerHTML;
			resolve(html.length <= %[1]d && new TextEncoder().encode(html).length <= %[1]d ? html : "");
		}, 200);
	})`, MaxResponseBytes, minBodyRunes)
	return chromedp.Run(ctx, chromedp.Evaluate[string](script, chromedp.EvalAwaitPromise, func(p *runtime.EvaluateParams) {
		p.ContextID = world.ExecutionContextID
	}))
}
