package aimodel

import (
	"net/url"
	"regexp"
	"strings"
)

// endpointVersion matches a trailing API version segment such as /v1 or /api/v3.
var endpointVersion = regexp.MustCompile(`(?i)/v\d+[a-z0-9.\-]*$`)

// NormalizeEndpoint keeps an endpoint that already carries its version segment
// (https://api.openai.com/v1, https://ark.cn-beijing.volces.com/api/v3) and
// appends /v1 to legacy versionless roots.
func NormalizeEndpoint(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || endpointVersion.MatchString(u.Path) {
		return base
	}
	return base + "/v1"
}

// AnthropicEndpoint drops the version segment because the Anthropic SDK appends
// v1/messages to the configured base URL itself.
func AnthropicEndpoint(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	u.Path = endpointVersion.ReplaceAllString(u.Path, "")
	return strings.TrimRight(u.String(), "/")
}
