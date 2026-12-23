package webreader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/internal/webvendor"
)

const readPageBase = "https://cloud-iqs.aliyuncs.com/readpage/"

// AliyunReader never sends its credential to a page host or follows redirects.
type AliyunReader struct{ client *http.Client }

// NewAliyunReader accepts a trusted transport for Host composition and wire tests.
func NewAliyunReader(transport http.RoundTripper) *AliyunReader {
	if transport == nil {
		transport = &http.Transport{DialContext: publicDial, TLSHandshakeTimeout: 5 * time.Second, MaxResponseHeaderBytes: 64 << 10, IdleConnTimeout: 30 * time.Second}
	}
	return &AliyunReader{client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (r *AliyunReader) Read(ctx context.Context, req Request, key string) (Result, error) {
	if key == "" {
		return Result{}, failure("not_configured")
	}
	if req.Mode == "" {
		req.Mode = Article
	}
	if req.Mode != Full && req.Mode != Article {
		return Result{}, failure("invalid_request")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if req.Mode == Full {
		return r.call(ctx, req, key, "scrape")
	}
	page, err := r.call(ctx, req, key, "basic")
	if err == nil || ctx.Err() != nil || localRejection(err) {
		return page, err
	}
	page, err = r.call(ctx, req, key, "scrape")
	if err != nil {
		return Result{}, err
	}
	page.Fallback = true
	return page, nil
}

func localRejection(err error) bool {
	var safe *Error
	return errors.As(err, &safe) && safe.Detail == "" && (safe.Category == "unsafe_url" || safe.Category == "invalid_request")
}

func (r *AliyunReader) call(ctx context.Context, req Request, key, tier string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := validateURL(ctx, req.URL); err != nil {
		return Result{}, err
	}
	u, _ := url.Parse(req.URL)
	// Apply the stricter dial-time address policy to every target before disclosure.
	if _, err := publicAddresses(ctx, u.Hostname()); err != nil {
		return Result{}, err
	}
	u.Fragment, u.RawFragment = "", ""
	mode := "article"
	if req.Mode == Full {
		mode = "normal"
	}
	payload := map[string]any{
		"url": u.String(), "formats": []string{"markdown"},
		"readability": map[string]string{"readabilityMode": mode},
		"pageTimeout": 14000, "maxAge": 0,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Result{}, &Error{Category: "invalid_request"}
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, readPageBase+tier, bytes.NewReader(body))
	if err != nil {
		return Result{}, &Error{Category: "fetch_failed"}
	}
	post.Header.Set("X-API-Key", key)
	post.Header.Set("Content-Type", "application/json")
	post.Header.Set("Accept", "application/json")
	res, err := r.client.Do(post)
	if err != nil {
		return Result{}, &Error{Category: "fetch_failed"}
	}
	defer res.Body.Close()
	limit := responseLimit(ctx)
	if res.ContentLength > limit {
		return Result{}, &Error{Category: "response_too_large"}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || ctx.Err() != nil {
		return Result{}, &Error{Category: "fetch_failed"}
	}
	if int64(len(raw)) > limit {
		return Result{}, &Error{Category: "response_too_large"}
	}
	var reply struct {
		Code json.RawMessage
		Data struct {
			Markdown string
			Metadata struct{ Title, Author, Description string }
		}
	}
	if res.StatusCode != http.StatusOK || json.Unmarshal(raw, &reply) != nil || len(reply.Code) > 0 && !successCode(reply.Code) {
		code, msg := webvendor.Message(raw, key)
		category := "http_status"
		switch code {
		case "ReadPage.SecurityRestrict":
			category = "unsafe_url"
		case "ReadPage.RequestTimeout", "Retrieval.ServiceBusy", "ServiceBusy":
			category = "fetch_failed"
		case "InvalidParameter", "ReadPage.InvalidParameter":
			category = "invalid_request"
		default:
			if res.StatusCode == http.StatusOK && code == "" {
				category = "extraction_failed"
			}
		}
		return Result{}, &Error{Category: category, Detail: webvendor.Detail(res.StatusCode, code, msg)}
	}
	text := strings.TrimSpace(reply.Data.Markdown)
	if text == "" {
		return Result{}, &Error{Category: "empty_content"}
	}
	meta := reply.Data.Metadata
	redact := func(s string) string { return strings.ReplaceAll(s, key, "[redacted]") }
	page := Result{
		URL: cleanURL(u.String(), u), Mode: req.Mode, Untrusted: true,
		Title: clip(redact(meta.Title), 512), Byline: clip(redact(meta.Author), 256),
		Excerpt: clip(redact(meta.Description), 1024),
		Warning: trustWarning + " Alibaba Cloud ReadPage " + tier + ".",
	}
	return withMarkdown(page, redact(text)), nil
}

func successCode(raw json.RawMessage) bool {
	switch strings.ToLower(strings.Trim(string(raw), "\"")) {
	case "", "null", "0", "200", "ok", "success":
		return true
	}
	return false
}
