package httpnode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const responseLimit = 1 << 20

var errRedirect = errors.New("HTTP 重定向超过三次")
var errRecipient = errors.New("HTTP 凭据与目标服务不匹配")

func Execute(ctx context.Context, c Config, cred Credential) (Result, error) {
	return execute(ctx, c, cred, false)
}

// ExecuteConnector uses the same HTTP node kernel, with a fixed service origin.
func ExecuteConnector(ctx context.Context, c Config, cred Credential) (Result, error) {
	return execute(ctx, c, cred, true)
}

func execute(ctx context.Context, c Config, cred Credential, fixedOrigin bool) (Result, error) {
	start := time.Now()
	if err := c.defaults(); err != nil {
		return Result{}, err
	}
	if err := ValidateURL(c.URL); err != nil {
		return Result{}, err
	}
	u, _ := target(c.URL)
	q := u.Query()
	for k, v := range c.Query {
		if err := ValidateField(k, v, false); err != nil {
			return Result{}, err
		}
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	payload, typ, err := c.payload()
	if err != nil {
		return Result{}, err
	}
	headers := http.Header{}
	if typ != "" {
		headers.Set("Content-Type", typ)
	}
	for k, v := range c.Headers {
		if err := ValidateField(k, v, true); err != nil {
			return Result{}, err
		}
		headers.Set(k, v)
	}
	if c.CredentialName != "" || cred.Value != "" {
		origin, _ := Origin(u.String())
		if c.CredentialName == "" || cred.Value == "" || !cred.Valid() || origin != cred.Origin {
			return Result{}, errRecipient
		}
	}
	redactor := cred.redactor()
	client := http.Client{Transport: credentialTransport{cred}, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(c.MediaURLs) > 0 {
			return errRecipient
		}
		if fixedOrigin {
			original, _ := Origin(via[0].URL.String())
			targetOrigin, e := Origin(req.URL.String())
			if e != nil || original != targetOrigin {
				return errRecipient
			}
		}
		if len(via) > 3 {
			return errRedirect
		}
		if _, err := target(req.URL.String()); err != nil {
			return err
		}
		req.Header.Del("Referer")
		if origin, _ := Origin(req.URL.String()); cred.Value != "" && origin != cred.Origin && redact(req.URL.String(), redactor) != req.URL.String() {
			return errRecipient
		}
		return nil
	}}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.Timeout)*time.Second)
	defer cancel()
	for attempt := 0; attempt <= c.Retries; attempt++ {
		req, e := http.NewRequestWithContext(ctx, c.Method, u.String(), bytes.NewReader(payload))
		if e != nil {
			return Result{}, errTarget
		}
		req.Header = headers.Clone()
		resp, e := client.Do(req)
		if e == nil {
			var result Result
			if len(c.MediaURLs) > 0 {
				// A recipient can reflect the token, even encoded or truncated.
				// No response content or headers may cross this boundary.
				result = Result{StatusCode: resp.StatusCode, Headers: http.Header{}, Body: ""}
			} else {
				result, e = readResult(resp, cred, redactor)
			}
			resp.Body.Close()
			if e == nil && (resp.StatusCode < c.SuccessMin || resp.StatusCode > c.SuccessMax) {
				e = fmt.Errorf("HTTP 响应状态码 %d 超出成功范围", resp.StatusCode)
			}
			if e == nil {
				result.DurationMS = time.Since(start).Milliseconds()
				return result, nil
			}
			err = e
		} else {
			for _, safe := range []error{ErrInternalAddress, errRedirect, errRecipient, errTarget} {
				if errors.Is(e, safe) {
					return Result{}, safe
				}
			}
			err = errors.New("HTTP 请求失败")
		}
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return Result{}, errors.New("HTTP 请求超时")
			}
			return Result{}, ctx.Err()
		}
	}
	return Result{}, err
}

// Inject into a transport-local clone. The redirect machinery never sees the
// injected header or query and therefore cannot copy it to a different origin.
type credentialTransport struct{ credential Credential }

func (t credentialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c := t.credential
	if c.Value != "" {
		origin, err := Origin(req.URL.String())
		if err != nil {
			return nil, err
		}
		if origin == c.Origin {
			req = req.Clone(req.Context())
			inject(req, c)
		}
	}
	return transport.RoundTrip(req)
}

func inject(req *http.Request, c Credential) {
	switch c.Mode {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+c.Value)
	case "header":
		req.Header.Set(c.Key, c.Value)
	case "query":
		q := req.URL.Query()
		q.Set(c.Key, c.Value)
		req.URL.RawQuery = q.Encode()
	}
}

func (c Credential) redactor() *strings.Replacer {
	if c.Value == "" {
		return nil
	}
	const mask = "[已脱敏]"
	return strings.NewReplacer(url.QueryEscape(c.Value), mask, url.PathEscape(c.Value), mask, c.Value, mask)
}

func redact(s string, redactor *strings.Replacer) string {
	if redactor == nil {
		return s
	}
	return redactor.Replace(s)
}

func (c Credential) scrub(v any, redactor *strings.Replacer) any {
	switch x := v.(type) {
	case string:
		return redact(x, redactor)
	case json.Number:
		if redact(x.String(), redactor) != x.String() {
			return "[已脱敏]"
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			if sensitive(k) || (c.Key != "" && strings.EqualFold(k, c.Key)) {
				out[redact(k, redactor)] = "[已脱敏]"
			} else {
				out[redact(k, redactor)] = c.scrub(item, redactor)
			}
		}
		return out
	case []any:
		for i, item := range x {
			x[i] = c.scrub(item, redactor)
		}
	}
	return v
}
func readResult(resp *http.Response, c Credential, redactor *strings.Replacer) (Result, error) {
	headers := http.Header{}
	for k, values := range resp.Header {
		if sensitive(k) || strings.EqualFold(k, c.Key) {
			headers.Set(redact(k, redactor), "[已脱敏]")
			continue
		}
		for _, v := range values {
			headers.Add(redact(k, redactor), redact(v, redactor))
		}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil {
		return Result{}, errors.New("读取 HTTP 响应失败")
	}
	typ, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	var body any
	switch {
	case len(raw) == 0:
		body = ""
	case typ == "application/json" || strings.HasSuffix(typ, "+json"):
		if len(raw) > responseLimit {
			return Result{}, errors.New("HTTP JSON 响应超过 1 MiB")
		}
		if !json.Valid(raw) {
			return Result{}, errors.New("HTTP 响应不是有效 JSON")
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			return Result{}, errors.New("HTTP 响应不是有效 JSON")
		}
		body = c.scrub(body, redactor)
	case len(raw) > responseLimit && c.Value != "":
		body = "[响应已截断并脱敏]"
	default:
		body = redact(string(raw[:min(len(raw), responseLimit)]), redactor)
	}
	return Result{StatusCode: resp.StatusCode, Headers: headers, Body: body}, nil
}
