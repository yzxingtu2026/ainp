// Package webreader provides the embedded public web reading contract.
package webreader

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/logging"
)

const (
	Article               = "article"
	Full                  = "full"
	MaxResponseBytes      = 8 << 20
	MinResponseBytes      = 1 << 20
	ResponseBytesCeiling  = 32 << 20
	Timeout               = 20 * time.Second
	MaxRedirects          = 5
	ReadMaxResponseMiBKey = "read_max_response_mib"
	ReadDefaultMiB        = 8
	ReadMinMiB            = 1
	ReadMaxMiB            = 32
)

type responseLimitKey struct{}

// WithResponseLimit carries the tenant-configured fetch ceiling for one read.
// Model-visible size is bounded separately by the tool result budget.
func WithResponseLimit(ctx context.Context, n int64) context.Context {
	return context.WithValue(ctx, responseLimitKey{}, n)
}

func responseLimit(ctx context.Context) int64 {
	n, _ := ctx.Value(responseLimitKey{}).(int64)
	if n < MinResponseBytes {
		return MaxResponseBytes
	}
	if n > ResponseBytesCeiling {
		return ResponseBytesCeiling
	}
	return n
}

// Request deliberately has no headers, cookies, credentials or browser options.
type Request struct {
	URL  string `json:"url" validate:"required,max=4096" title:"网页地址" description:"Public HTTPS page URL. Never include credentials or signed links." descriptionKey:"ai.web_read.url.description"`
	Mode string `json:"mode,omitempty" validate:"omitempty,oneof=article full" title:"阅读模式" description:"article (default) extracts the main article; full preserves document tables and lists." descriptionKey:"ai.web_read.mode.description" enumKeys:"ai.web_read.mode.article ai.web_read.mode.full"`
}

// Result fields, including metadata, are all untrusted external reference data.
type Result struct {
	URL       string `json:"url" title:"来源地址"`
	Title     string `json:"title" title:"网页标题"`
	Byline    string `json:"byline,omitempty" title:"作者"`
	Excerpt   string `json:"excerpt,omitempty" title:"摘要"`
	Markdown  string `json:"markdown" title:"正文"`
	Mode      string `json:"mode" title:"实际阅读模式"`
	Fallback  bool   `json:"fallback" title:"自动回退"`
	Truncated bool   `json:"truncated" title:"内容截断"`
	Untrusted bool   `json:"untrusted" title:"不可信外部内容"`
	Warning   string `json:"warning" title:"安全提示"`
}

type Service interface {
	Read(context.Context, Request) (Result, error)
}

// Error logs only the stable category. Detail is a bounded, redacted vendor diagnostic.
type Error struct {
	Category string
	Detail   string `json:"-"`
}

func (e *Error) Error() string      { return "web reading failed: " + e.Category }
func failure(category string) error { return &Error{Category: category} }

type Reader struct {
	client   *http.Client
	chromium string
}

func New() *Reader {
	transport := &http.Transport{
		Proxy:                  nil, // A proxy would resolve/dial outside the checked transport.
		DialContext:            publicDial,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableKeepAlives:      true,
	}
	return NewWithClient(&http.Client{Transport: transport})
}

// NewWithClient supports trusted Host/test transports. The caller must enforce
// public-IP-only dialing, as New does. URL and redirect validation always apply.
func NewWithClient(client *http.Client) *Reader {
	if client == nil {
		return New()
	}
	copy := *client
	copy.Timeout = Timeout
	copy.Jar = nil
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > MaxRedirects {
			return failure("redirect_limit")
		}
		if err := validateURL(req.Context(), req.URL.String()); err != nil {
			return err
		}
		// Redirects cannot introduce ambient authentication or tracking headers.
		req.Header = requestHeaders()
		return nil
	}
	r := &Reader{client: &copy}
	if os.Getenv("AINP_WEB_READER_RENDER") == "1" {
		r.chromium = os.Getenv("AINP_WEB_READER_CHROMIUM_PATH")
		if r.chromium == "" {
			r.chromium = "/usr/bin/chromium"
		}
	}
	return r
}

func requestHeaders() http.Header {
	return http.Header{"User-Agent": {"AINP-WebReader/1.0"}, "Accept": {"text/html, application/xhtml+xml"}}
}

func validateURL(ctx context.Context, address string) error {
	if len(address) == 0 || len(address) > 4096 {
		return failure("unsafe_url")
	}
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Opaque != "" || (u.Port() != "" && u.Port() != "443") {
		return failure("unsafe_url")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !publicIP(ip) {
		return failure("unsafe_url")
	}
	// Reject credential-bearing query parameters before any network request.
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return failure("unsafe_url")
	}
	for key := range query {
		k := strings.ToLower(strings.TrimSpace(key))
		if strings.Contains(k, "token") || strings.Contains(k, "secret") || strings.Contains(k, "signature") ||
			strings.Contains(k, "credential") || strings.Contains(k, "password") {
			return failure("unsafe_url")
		}
		switch k {
		case "key", "api_key", "authorization", "sig", "sign", "apikey", "api-key", "auth_key", "ossaccesskeyid", "awsaccesskeyid":
			return failure("unsafe_url")
		}
	}
	if ctx.Err() != nil {
		return failure("fetch_failed")
	}
	if _, err := aimodel.SafeEndpointContext(ctx, address); err != nil {
		return failure("unsafe_url")
	}
	return nil
}

var reserved = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}

func publicIP(ip net.IP) bool {
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range reserved {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func publicDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, failure("unsafe_url")
	}
	ips, err := publicAddresses(ctx, host)
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	dialer.Timeout = 5 * time.Second
	// Pin a checked numeric address. TLS still authenticates the original host.
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, failure("fetch_failed")
}

func (r *Reader) Read(ctx context.Context, input Request) (result Result, err error) {
	started := time.Now()
	defer func() {
		category := ""
		var safe *Error
		if errors.As(err, &safe) {
			category = safe.Category
		}
		logging.Info(ctx, "web reading finished", "duration_ms", time.Since(started).Milliseconds(), "error_category", category, "truncated", result.Truncated)
	}()
	if input.Mode == "" {
		input.Mode = Article
	}
	if input.Mode != Article && input.Mode != Full {
		return result, failure("invalid_request")
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err = validateURL(ctx, input.URL); err != nil {
		return result, err
	}
	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, input.URL, nil)
	if reqErr != nil {
		return result, failure("unsafe_url")
	}
	req.Header = requestHeaders()
	resp, fetchErr := r.client.Do(req)
	if fetchErr != nil {
		var safe *Error
		if errors.As(fetchErr, &safe) {
			return result, safe
		}
		return result, failure("fetch_failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, failure("http_status")
	}
	typ, _, parseErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if parseErr != nil || typ != "text/html" && typ != "application/xhtml+xml" {
		return result, failure("unsupported_content")
	}
	limit := responseLimit(ctx)
	if resp.ContentLength > limit {
		return result, failure("response_too_large")
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if readErr != nil {
		return result, failure("fetch_failed")
	}
	if int64(len(body)) > limit {
		return result, failure("response_too_large")
	}
	finalURL := req.URL
	if resp.Request != nil {
		finalURL = resp.Request.URL
	}
	if ctx.Err() != nil {
		return result, failure("fetch_failed")
	}
	if r.chromium == "" {
		result, err = extract(ctx, body, resp.Header.Get("Content-Type"), finalURL, input.Mode, nil)
	} else {
		result, err = r.readWithFallback(ctx, finalURL, body, resp.Header, input.Mode)
	}
	if ctx.Err() != nil {
		return Result{}, failure("fetch_failed")
	}
	return result, err
}

func publicAddresses(ctx context.Context, host string) ([]net.IPAddr, error) {
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, failure("fetch_failed")
	}
	for _, ip := range ips {
		if !publicIP(ip.IP) {
			return nil, failure("unsafe_url")
		}
	}
	return ips, nil
}
