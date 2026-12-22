package webreader

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
)

const (
	maxBrowserRequests    = 64
	maxResourceBytes      = 4 << 20
	maxTotalResourceBytes = 16 << 20
	// Keep origin and script semantics for SPA bootstrapping. Forbid workers,
	// frames, new windows, form submission, downloads and non-HTTPS connections.
	renderCSP = "sandbox allow-scripts allow-same-origin; default-src 'none'; script-src https: 'unsafe-inline'; style-src https: 'unsafe-inline'; connect-src https:; worker-src 'none'; base-uri 'none'"
)

// intercept never resumes a browser request on the native network. Serve the
// checked document once at its final URL and deny subsequent navigations.
// The bounded queue keeps HTTP and DevTools calls off the event reader.
func (r *Reader) intercept(tab context.Context, abort context.CancelFunc, body []byte, headers http.Header) func() {
	ctx, cancel := context.WithCancel(tab)
	queue := make(chan *fetch.EventRequestPaused, maxBrowserRequests)
	var count int
	err := chromedp.Listen(ctx, func(event any) {
		if req, ok := event.(*fetch.EventRequestPaused); ok {
			count++
			if count > maxBrowserRequests {
				abort()
				return
			}
			queue <- req
		}
	})
	if err != nil {
		abort()
		return cancel
	}
	var served atomic.Bool
	var total atomic.Int64
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-queue:
					var data []byte
					var h http.Header
					if ev.Request != nil && ev.Request.Method == http.MethodGet {
						switch ev.ResourceType {
						case network.ResourceTypeDocument:
							if served.CompareAndSwap(false, true) {
								data, h = body, headers
							}
						case network.ResourceTypeScript, network.ResourceTypeStylesheet, network.ResourceTypeXHR, network.ResourceTypeFetch:
							data, h = r.resource(ctx, ev.Request.URL, &total)
						}
					}
					if h == nil {
						_, _ = chromedp.Call(ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: ev.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
						continue
					}
					_, err := chromedp.Call(ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
						RequestID: ev.RequestID, ResponseCode: http.StatusOK, Body: data,
						ResponseHeaders: browserHeaders(h, ev.ResourceType == network.ResourceTypeDocument),
					})
					if err != nil {
						abort()
						return
					}
				}
			}
		})
	}
	return func() {
		cancel()
		workers.Wait()
	}
}

func (r *Reader) resource(ctx context.Context, address string, total *atomic.Int64) ([]byte, http.Header) {
	if total.Load() >= maxTotalResourceBytes || validateURL(ctx, address) != nil {
		return nil, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil
	}
	req.Header = requestHeaders()
	req.Header.Set("Accept", "*/*")
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, nil
	}
	defer resp.Body.Close()
	disposition, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxResourceBytes || strings.EqualFold(disposition, "attachment") {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResourceBytes+1))
	if err != nil || total.Add(int64(len(data))) > maxTotalResourceBytes || len(data) > maxResourceBytes {
		return nil, nil
	}
	return data, resp.Header
}

func browserHeaders(h http.Header, document bool) []*fetch.HeaderEntry {
	out := []*fetch.HeaderEntry{{Name: "Cache-Control", Value: "no-store"}}
	if document {
		out = append(out, &fetch.HeaderEntry{Name: "Content-Security-Policy", Value: renderCSP})
	}
	for _, name := range []string{"Content-Type", "Content-Security-Policy", "Access-Control-Allow-Origin", "X-Content-Type-Options"} {
		for _, value := range h.Values(name) {
			out = append(out, &fetch.HeaderEntry{Name: name, Value: value})
		}
	}
	return out
}
