package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type bochaAdapter struct{ client *http.Client }
type aliyunAdapter struct{ client *http.Client }

func post(ctx context.Context, client *http.Client, endpoint, key string, payload, output any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return ErrProvider
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrProvider
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return ErrProvider
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return ErrRate
	}
	const maxBytes = 2 << 20
	if res.ContentLength > maxBytes {
		return ErrProvider
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil || len(raw) > maxBytes {
		return ErrProvider
	}
	if res.StatusCode != http.StatusOK {
		code, message := vendorMessage(raw, key)
		return &ProviderError{Status: res.StatusCode, Code: code, Message: message}
	}
	if json.Unmarshal(raw, output) != nil {
		return ErrProvider
	}
	return nil
}

// vendorMessage extracts only the vendor's own code/message fields, never the
// raw body, so downstream summaries stay bounded and credential-free.
func vendorMessage(raw []byte, key string) (string, string) {
	var body struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return "", ""
	}
	code := ""
	switch v := body.Code.(type) {
	case string:
		code = v
	case float64:
		code = strconv.FormatInt(int64(v), 10)
	}
	message := body.Message
	if message == "" {
		message = body.Msg
	}
	return sanitizeDetail(code, key), sanitizeDetail(message, key)
}

func sanitizeDetail(text, key string) string {
	if key != "" {
		text = strings.ReplaceAll(text, key, "[redacted]")
	}
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	return clip(text, 200)
}

func (a bochaAdapter) Search(ctx context.Context, r Request, key string) ([]Item, error) {
	payload := map[string]any{"query": r.Query, "count": r.Count, "summary": true}
	if r.Freshness != "" {
		payload["freshness"] = map[string]string{"day": "oneDay", "week": "oneWeek", "month": "oneMonth", "year": "oneYear"}[r.Freshness]
	}
	if r.Site != "" {
		payload["include"] = r.Site
	}
	var reply struct {
		Code    int
		Message string
		Data    struct {
			WebPages struct {
				Value []struct{ Name, URL, Snippet, Summary, DatePublished string }
			}
		}
	}
	if err := post(ctx, a.client, "https://api.bocha.cn/v1/web-search", key, payload, &reply); err != nil {
		return nil, err
	}
	if reply.Code != 200 {
		return nil, &ProviderError{Status: http.StatusOK, Code: strconv.Itoa(reply.Code), Message: sanitizeDetail(reply.Message, key)}
	}
	if reply.Data.WebPages.Value == nil {
		return nil, ErrProvider
	}
	var items []Item
	for _, row := range reply.Data.WebPages.Value {
		text := row.Summary
		if text == "" {
			text = row.Snippet
		}
		items = append(items, Item{Title: row.Name, URL: row.URL, Snippet: text, PublishedAt: row.DatePublished})
	}
	return items, nil
}

func (a aliyunAdapter) Search(ctx context.Context, r Request, key string) ([]Item, error) {
	// CNLiteBasic supports both site filtering and more than ten results.
	params := map[string]string{"numResults": strconv.Itoa(r.Count)}
	if r.Site != "" {
		params["includeSites"] = r.Site
	}
	payload := map[string]any{"query": r.Query, "engineType": "CNLiteBasic", "advancedParams": params}
	if r.Freshness != "" {
		payload["timeRange"] = map[string]string{"day": "OneDay", "week": "OneWeek", "month": "OneMonth", "year": "OneYear"}[r.Freshness]
	}
	var reply struct {
		PageItems []struct{ Title, Link, Snippet, PublishedTime string }
	}
	if err := post(ctx, a.client, "https://cloud-iqs.aliyuncs.com/search/unified", key, payload, &reply); err != nil {
		return nil, err
	}
	if reply.PageItems == nil {
		return nil, ErrProvider
	}
	var items []Item
	for _, row := range reply.PageItems {
		items = append(items, Item{Title: row.Title, URL: row.Link, Snippet: row.Snippet, PublishedAt: row.PublishedTime})
	}
	return items, nil
}
