package httpnode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// ConnectorClient confines a protocol session (including its session headers) to
// its configured origin. Each connection still passes the public-IP dial checks.
func ConnectorClient(endpoint string, credential Credential) (*http.Client, error) {
	if err := ValidateURL(endpoint); err != nil {
		return nil, err
	}
	origin, err := Origin(endpoint)
	if err != nil {
		return nil, err
	}
	if credential.Value != "" && (!credential.Valid() || credential.Origin != origin) {
		return nil, errRecipient
	}
	return &http.Client{Transport: connectorTransport{origin, credential}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

type connectorTransport struct {
	origin     string
	credential Credential
}

var ErrUnreachable = errors.New("连接器目标不可达")

func (t connectorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	origin, err := Origin(req.URL.String())
	if err != nil || origin != t.origin {
		return nil, errRecipient
	}
	res, err := (credentialTransport{t.credential}).RoundTrip(req)
	if err != nil {
		if errors.Is(err, ErrInternalAddress) || errors.Is(err, context.DeadlineExceeded) || req.Context().Err() != nil {
			return nil, err
		}
		return nil, ErrUnreachable
	}
	res.Body = http.MaxBytesReader(nil, res.Body, responseLimit)
	return res, nil
}

// SafeJSON returns the same redacted representation as an HTTP node response.
func (c Credential) SafeJSON(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil || len(raw) > responseLimit {
		return nil, errors.New("连接器响应无效或过大")
	}
	var data any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil {
		return nil, err
	}
	return json.Marshal(c.scrub(data, c.redactor()))
}

// ReadDocument downloads one complete spec, rejecting redirects and oversized documents.
func ReadDocument(ctx context.Context, endpoint string, cred Credential) ([]byte, error) {
	client, err := ConnectorClient(endpoint, cred)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errTarget
	}
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrInternalAddress) {
			return nil, ErrInternalAddress
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("读取接口文档超时")
		}
		return nil, ErrUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, errors.New("读取接口文档失败")
	}
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, errors.New("接口文档过大或读取失败")
	}
	return raw, nil
}

// ContainsSecret checks decoded metadata before it is persisted as a capability.
func (c Credential) ContainsSecret(value any) bool {
	redactor := c.redactor()
	var contains func(any) bool
	contains = func(v any) bool {
		switch x := v.(type) {
		case string:
			return redact(x, redactor) != x
		case map[string]any:
			for k, val := range x {
				if contains(k) || contains(val) {
					return true
				}
			}
		case []any:
			for _, val := range x {
				if contains(val) {
					return true
				}
			}
		}
		return false
	}
	return contains(value)
}
