package aimodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/diagnostic"
)

const MaxDiscoveryBody = 2 << 20

type RemoteModel struct {
	ID                    string       `json:"id"`
	DisplayName           string       `json:"display_name"`
	SuggestedType         ModelType    `json:"suggested_type,omitempty"`
	SuggestedCapabilities Capabilities `json:"suggested_capabilities"`
	SuggestedLimits       Limits       `json:"suggested_limits"`
	MetadataSource        string       `json:"metadata_source"`
	MetadataConfirmed     bool         `json:"metadata_confirmed"`
	Imported              bool         `json:"imported"`
}
type RemoteModelPage struct {
	Items      []RemoteModel `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
}
type DiscoveryRequest struct {
	BaseURL, APIKey, Cursor string
	Limit                   int
}
type ModelDiscoveryProvider interface {
	Discover(context.Context, DiscoveryRequest) (RemoteModelPage, error)
}

type HTTPDiscoveryAdapter struct {
	Protocol string
	Client   *http.Client
}

func NewHTTPDiscoveryAdapter(protocol string) *HTTPDiscoveryAdapter {
	return &HTTPDiscoveryAdapter{Protocol: protocol, Client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (a *HTTPDiscoveryAdapter) Discover(ctx context.Context, in DiscoveryRequest) (RemoteModelPage, error) {
	base := in.BaseURL
	if base == "" {
		if a.Protocol == ProtocolAnthropic {
			base = "https://api.anthropic.com"
		} else {
			base = "https://api.openai.com"
		}
	}
	u, err := SafeEndpoint(base)
	if err != nil {
		return RemoteModelPage{}, err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/models"
	q := u.Query()
	if in.Cursor != "" {
		if a.Protocol == ProtocolAnthropic {
			q.Set("after_id", in.Cursor)
		} else {
			q.Set("after", in.Cursor)
		}
	}
	if in.Limit <= 0 || in.Limit > 100 {
		in.Limit = 100
	}
	q.Set("limit", fmt.Sprint(in.Limit))
	u.RawQuery = q.Encode()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if a.Protocol == ProtocolAnthropic {
		req.Header.Set("x-api-key", in.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+in.APIKey)
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		category := diagnostic.UpstreamConnect
		if errors.Is(err, context.DeadlineExceeded) {
			category = diagnostic.UpstreamTimeout
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			category = diagnostic.UpstreamDNS
		}
		return RemoteModelPage{}, diagnostic.New(category, "ai.model_discovery.request", "model discovery request failed", err, upstreamAttributes(u, 0))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		category := diagnostic.UpstreamHTTPStatus
		if resp.StatusCode == http.StatusTooManyRequests {
			category = diagnostic.RateLimited
		}
		return RemoteModelPage{}, diagnostic.New(category, "ai.model_discovery.response_status", "model discovery returned non-success status", fmt.Errorf("status %d", resp.StatusCode), upstreamAttributes(u, resp.StatusCode))
	}
	var raw struct {
		Data    []json.RawMessage `json:"data"`
		HasMore bool              `json:"has_more"`
		LastID  string            `json:"last_id"`
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxDiscoveryBody+1))
	if readErr != nil || len(body) > MaxDiscoveryBody {
		return RemoteModelPage{}, diagnostic.New(diagnostic.UpstreamInvalidResponse, "ai.model_discovery.body_limit", "model discovery response exceeds body limit", readErr, upstreamAttributes(u, resp.StatusCode))
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return RemoteModelPage{}, diagnostic.New(diagnostic.UpstreamInvalidResponse, "ai.model_discovery.decode", "invalid model discovery response", err, upstreamAttributes(u, resp.StatusCode))
	}
	if len(raw.Data) > 1000 {
		return RemoteModelPage{}, fmt.Errorf("model discovery response exceeds item limit")
	}
	out := RemoteModelPage{Items: make([]RemoteModel, 0, len(raw.Data))}
	native := a.nativeMetadata(ctx, in, u)
	for _, v := range raw.Data {
		var entry struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(v, &entry) != nil || strings.TrimSpace(entry.ID) == "" {
			continue
		}
		if enriched, ok := native[entry.ID]; ok {
			v = enriched
		}
		out.Items = append(out.Items, ParseDiscoveryMetadata(entry.ID, a.Protocol, v))
	}
	if raw.HasMore {
		out.NextCursor = raw.LastID
	}
	return out, nil
}

func upstreamAttributes(u *url.URL, status int) map[string]any {
	return map[string]any{"upstream_service": "ai_model_provider", "upstream_host": u.Host, "upstream_method": http.MethodGet, "upstream_path": u.EscapedPath(), "upstream_status": status}
}

func SafeEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("unsafe provider endpoint")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return nil, fmt.Errorf("unsafe provider endpoint")
	}
	addrs, err := net.LookupIP(host)
	if err != nil {
		return nil, fmt.Errorf("provider endpoint cannot be resolved")
	}
	for _, ip := range addrs {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, fmt.Errorf("unsafe provider endpoint")
		}
	}
	return u, nil
}

// Native metadata is optional: an unavailable endpoint must never hide the model list.
func (a *HTTPDiscoveryAdapter) nativeMetadata(ctx context.Context, in DiscoveryRequest, listURL *url.URL) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	// Aliyun Bailian serves the native metadata API for both the compatible-mode
	// and Responses protocols under the same maas host and key.
	maas := strings.HasSuffix(strings.ToLower(listURL.Hostname()), ".maas.aliyuncs.com")
	if !maas || (a.Protocol != ProtocolOpenAICompatible && a.Protocol != ProtocolOpenAI) {
		return out
	}
	native := *listURL
	native.Path = "/api/v1/models"
	native.RawQuery = ""
	checked, err := SafeEndpoint(native.String())
	if err != nil {
		return out
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, checked.String(), nil)
	req.Header.Set("Authorization", "Bearer "+in.APIKey)
	resp, err := a.Client.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxDiscoveryBody+1))
	if err != nil || len(body) > MaxDiscoveryBody {
		return out
	}
	var page struct {
		Data []json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &page) != nil || len(page.Data) > 1000 {
		return out
	}
	for _, item := range page.Data {
		var m struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(item, &m) == nil && m.ID != "" {
			out[m.ID] = item
		}
	}
	return out
}
