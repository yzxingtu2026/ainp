package httpnode

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// Config contains only graph data. Secrets are resolved separately for each execution.
type Config struct {
	MediaURLs      map[string]string `json:"-"` // worker-only, never accepted from the graph
	Method         string            `json:"method" validate:"required,oneof=GET POST PUT PATCH DELETE HEAD" title:"请求方法"`
	URL            string            `json:"url" validate:"required,max=8192" title:"目标地址"`
	Headers        map[string]string `json:"headers,omitempty" title:"请求头"`
	Query          map[string]string `json:"query,omitempty" title:"查询参数"`
	BodyType       string            `json:"body_type,omitempty" validate:"omitempty,oneof=none json form raw" title:"请求体类型"`
	Body           any               `json:"body,omitempty" title:"请求体"`
	Timeout        int               `json:"timeout_seconds,omitempty" validate:"omitempty,min=1,max=600" title:"超时秒数"`
	Retries        int               `json:"retries,omitempty" validate:"omitempty,min=0,max=5" title:"重试次数"`
	SuccessMin     int               `json:"success_min,omitempty" validate:"omitempty,min=100,max=599" title:"成功状态码下限"`
	SuccessMax     int               `json:"success_max,omitempty" validate:"omitempty,min=100,max=599" title:"成功状态码上限"`
	CredentialName string            `json:"credential_name,omitempty" title:"凭据名称"`
}
type Result struct {
	StatusCode int         `json:"status_code" title:"响应状态码"`
	Headers    http.Header `json:"headers" title:"响应头"`
	Body       any         `json:"body" title:"响应正文"`
	DurationMS int64       `json:"duration_ms" title:"耗时毫秒"`
}
type Credential struct {
	Mode, Key, Origin string
	Value             string `json:"-"`
}

func sensitive(k string) bool {
	k = strings.ToLower(strings.ReplaceAll(k, "-", "_"))
	for _, s := range []string{"authorization", "cookie", "password", "secret", "token", "api_key", "apikey", "access_key", "private_key", "signature"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}
func headerOK(k string) bool {
	switch strings.ToLower(k) {
	case "host", "connection", "proxy-connection", "proxy-authorization", "upgrade", "transfer-encoding", "content-length", "trailer", "te":
		return false
	}
	return httpguts.ValidHeaderFieldName(k)
}
func (c Credential) Valid() bool {
	switch c.Mode {
	case "bearer":
		return c.Key == "" && httpguts.ValidHeaderFieldValue(c.Value)
	case "header":
		return headerOK(c.Key) && httpguts.ValidHeaderFieldValue(c.Value)
	case "query":
		return c.Key != "" && httpguts.ValidHeaderFieldName(c.Key)
	}
	return false
}

func (c Config) payload() ([]byte, string, error) {
	switch c.BodyType {
	case "", "none":
		if c.Body == nil {
			return nil, "", nil
		}
	case "json":
		body := c.Body
		if len(c.MediaURLs) > 0 {
			fields, ok := body.(map[string]any)
			if !ok {
				return nil, "", errors.New("媒体交付需要 JSON 对象")
			}
			copy := maps.Clone(fields)
			for k, address := range c.MediaURLs {
				copy[k] = address
			}
			body = copy
		}
		data, err := json.Marshal(body)
		return data, "application/json", err
	case "raw":
		if s, ok := c.Body.(string); ok {
			return []byte(s), "text/plain", nil
		}
	case "form":
		if fields, ok := c.Body.(map[string]any); ok {
			values := url.Values{}
			for k, v := range fields {
				s, ok := v.(string)
				if !ok {
					return nil, "", errors.New("表单值须为文本")
				}
				values.Set(k, s)
			}
			return []byte(values.Encode()), "application/x-www-form-urlencoded", nil
		}
	}
	return nil, "", errors.New("HTTP 请求体与类型不匹配")
}

func (c *Config) defaults() error {
	switch c.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD":
	default:
		return errors.New("HTTP 方法无效")
	}
	if c.Timeout == 0 {
		c.Timeout = 30
	}
	if c.SuccessMin == 0 {
		c.SuccessMin = 200
	}
	if c.SuccessMax == 0 {
		c.SuccessMax = 299
	}
	if c.Timeout < 1 || c.Timeout > 600 || c.Retries < 0 || c.Retries > 5 || c.SuccessMin < 100 || c.SuccessMax > 599 || c.SuccessMin > c.SuccessMax {
		return errors.New("HTTP 超时、重试或状态码范围无效")
	}
	return nil
}

// ValidateURL also rejects credential fields in query strings embedded in the graph.
func ValidateURL(raw string) error {
	u, err := target(raw)
	if err != nil {
		return err
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return errTarget
	}
	for k := range q {
		if sensitive(k) {
			return errors.New("敏感参数须使用凭据引用")
		}
	}
	return nil
}

// ValidateField rejects inline authentication in either a graph or a resolved request.
func ValidateField(key, value string, header bool) error {
	if sensitive(key) {
		return errors.New("敏感参数须使用凭据引用")
	}
	if header && (!headerOK(key) || !httpguts.ValidHeaderFieldValue(value)) {
		return errors.New("HTTP 请求头无效")
	}
	return nil
}
