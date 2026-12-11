package connector

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow/httpnode"
)

// The SDK formats some transport failures as protocol text. Preserve the typed
// transport cause locally without exposing the URL, session ID or peer message.
type sessionTransport struct {
	http.RoundTripper
	cancel context.CancelCauseFunc
}

func (t sessionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.RoundTripper.RoundTrip(r)
	if err != nil {
		t.cancel(err)
	}
	return res, err
}

var (
	ErrMCPTimeout  = errors.New("MCP 连接超时")
	ErrMCPProtocol = errors.New("MCP 协议错误或工具请求失败")
)

func mcpFailure(ctx context.Context, err error) error {
	err = errors.Join(err, context.Cause(ctx))
	var timeout net.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		return ErrMCPTimeout
	case errors.Is(err, httpnode.ErrInternalAddress):
		return httpnode.ErrInternalAddress
	case errors.Is(err, httpnode.ErrUnreachable):
		return httpnode.ErrUnreachable
	default:
		return ErrMCPProtocol
	}
}
func session(ctx context.Context, stop context.CancelCauseFunc, endpoint string, cred httpnode.Credential) (*mcp.ClientSession, error) {
	httpClient, err := httpnode.ConnectorClient(endpoint, cred)
	if err != nil {
		return nil, err
	}
	httpClient.Transport = sessionTransport{httpClient.Transport, stop}
	client := mcp.NewClient(&mcp.Implementation{Name: "ainp-workflow", Version: "1"}, &mcp.ClientOptions{Logger: slog.New(slog.DiscardHandler)})
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return nil, mcpFailure(ctx, err)
	}
	if s.InitializeResult() == nil || s.InitializeResult().Capabilities == nil || s.InitializeResult().Capabilities.Tools == nil {
		s.Close()
		return nil, errors.New("MCP 服务未声明工具能力")
	}
	return s, nil
}
func DiscoverMCP(ctx context.Context, endpoint string, cred httpnode.Credential) ([]Capability, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	s, err := session(ctx, stop, endpoint, cred)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	caps := []Capability{}
	seen := map[string]bool{}
	params := &mcp.ListToolsParams{}
	for page := 0; page < 64; page++ {
		res, err := s.ListTools(ctx, params)
		if err != nil {
			return nil, mcpFailure(ctx, err)
		}
		for _, tool := range res.Tools {
			if tool == nil || len(caps) >= MaxCapabilities || seen[tool.Name] {
				return nil, errors.New("MCP 工具目录重复或过大")
			}
			seen[tool.Name] = true
			raw, err := cred.SafeJSON(tool)
			if err != nil {
				return nil, err
			}
			var info struct {
				Name, Description string
				InputSchema       map[string]any
			}
			if json.Unmarshal(raw, &info) != nil || info.Name != tool.Name {
				return nil, errors.New("MCP 工具定义无效")
			}
			risk := "medium" // Untrusted read-only hints never waive external-call confirmation.
			cap, err := newCapability(info.Name, info.Description, risk, info.InputSchema, nil)
			if err != nil {
				return nil, err
			}
			caps = append(caps, cap)
		}
		if res.NextCursor == "" {
			sort.Slice(caps, func(i, j int) bool { return caps[i].Name < caps[j].Name })
			return caps, nil
		}
		params.Cursor = res.NextCursor
	}
	return nil, errors.New("MCP 工具目录分页超过上限")
}
func CallMCP(ctx context.Context, endpoint string, cred httpnode.Credential, name string, args map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	s, err := session(ctx, stop, endpoint, cred)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, mcpFailure(ctx, err)
	}
	if res.IsError {
		return nil, errors.New("MCP 工具执行失败")
	}
	return cred.SafeJSON(map[string]any{"content": res.Content})
}
