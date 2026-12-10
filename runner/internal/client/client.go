// Package client speaks the tenant runner protocol. Only fixed error categories may leave it.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	p "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/runner/internal/transport"
)

type Client struct {
	base, token string
	http        *http.Client
}

var (
	unavailable = errors.New("节点暂不可用，请核对心跳与凭据状态")
	rejected    = errors.New("平台拒绝节点请求，请检查服务端状态")
	retryable   = errors.New("节点连接暂不可用")
	conflict    = errors.New("作业租约或节点状态已变化")
	sequence    = errors.New("输出序号已变化")
)

func New(base, token string) (*Client, error) {
	base, err := transport.Base(base)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("请配置节点凭据")
	}
	return &Client{base, token, transport.Client(70 * time.Second)}, nil
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return errors.New("节点请求编码失败")
	}
	// Unknown body length selects HTTP chunked framing for the NDJSON stream.
	var body io.Reader = bytes.NewReader(raw)
	if path == p.StreamPath {
		body = io.NopCloser(bytes.NewReader(append(raw, '\n')))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, body)
	if err != nil {
		return errors.New("节点请求地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	if path == p.StreamPath {
		req.Header.Set("Content-Type", "application/x-ndjson")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return retryable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 || resp.StatusCode >= 500 {
		return retryable
	}
	var env struct {
		Code *int            `json:"code"`
		Key  string          `json:"message_key"`
		Data json.RawMessage `json:"data"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || json.Unmarshal(data, &env) != nil || env.Code == nil {
		return retryable
	}
	if resp.StatusCode != http.StatusOK || *env.Code != 0 {
		switch env.Key {
		case p.VersionMismatch:
			return errors.New("节点协议不匹配，请安装与平台配套的 runner 版本")
		case p.NodeUnavailable:
			return unavailable
		case p.InvalidToken, p.RevokedToken, p.TenantMismatch:
			return errors.New("节点不可用，请核对节点状态与租户凭据")
		case p.InvalidSequence:
			return sequence
		case p.LeaseConflict, p.LeaseExpired, p.JobTimeout, p.JobNotFound, p.OutputLimit, p.JobCancelled:
			return conflict
		default:
			return rejected
		}
	}
	if len(env.Data) == 0 || string(env.Data) == "null" || json.Unmarshal(env.Data, out) != nil {
		return errors.New("节点协议响应无效")
	}
	return nil
}

func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func retry(ctx context.Context, op func() error) error {
	for backoff := 100 * time.Millisecond; ; backoff = min(5*time.Second, backoff*2) {
		err := op()
		if !errors.Is(err, retryable) {
			return err
		}
		if !pause(ctx, backoff) {
			return ctx.Err()
		}
	}
}
