package aimodelruntime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const (
	dashScopeVideoPath = "/api/v1/services/aigc/video-generation/video-synthesis"
	maxVideoTaskBody   = 1 << 20
	MaxVideoBytes      = 256 << 20
)

var dashScopeTaskID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,256}$`)

// DashScopeVideoAdapter implements only the wan2.7 native async video protocol.
// It never retains responses, artifact URLs, credentials or request bodies.
type DashScopeVideoAdapter struct{ Client HTTPClient }

func NewDashScopeVideoAdapter(client HTTPClient) *DashScopeVideoAdapter {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &DashScopeVideoAdapter{Client: client}
}

type dashScopeVideoResponse struct {
	RequestID string `json:"request_id"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Output    struct {
		TaskID   string `json:"task_id"`
		Status   string `json:"task_status"`
		VideoURL string `json:"video_url"`
		Param    string `json:"param"`
		Code     string `json:"code"`
		Message  string `json:"message"`
	} `json:"output"`
	Usage struct {
		Duration   *float64 `json:"duration"`
		SR         *int     `json:"SR"`
		VideoCount *int     `json:"video_count"`
	} `json:"usage"`
}

func (a *DashScopeVideoAdapter) Submit(ctx context.Context, in VideoAdapterRequest) (string, error) {
	if err := in.Request.Validate(); err != nil {
		return "", err
	}
	// Apply the protocol's profile even for a custom gateway. A pinned different
	// profile cannot change this adapter's wire contract.
	if pinned, _ := videoPinnedProfile(in.Model); pinned != "" && pinned != "bailian" {
		return "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "dashscope_video 仅支持 bailian video_profile"}
	}
	intent, err := prepareBailianVideoIntent(in.Request)
	if err != nil {
		return "", err
	}
	input := map[string]any{"prompt": intent.Prompt}
	if len(intent.References) > 0 {
		media := make([]map[string]string, 0, len(intent.References))
		for _, role := range []VideoReferenceRole{VideoFirstFrame, VideoLastFrame} {
			for _, ref := range intent.References {
				if ref.Role != role {
					continue
				}
				source := ref.URL
				if source == "" {
					data, mediaType, err := decodeVideoReference(ref)
					if err != nil {
						return "", err
					}
					source = "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
				}
				media = append(media, map[string]string{"type": string(ref.Role), "url": source})
			}
		}
		input["media"] = media
	}
	params := map[string]any{"resolution": intent.Resolution, "duration": intent.Duration, "watermark": *intent.Watermark}
	if intent.Ratio != "" {
		params["ratio"] = intent.Ratio
	}
	if in.Model == nil {
		return "", videoWireError("resolve", "视频模型配置缺失")
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "input": input, "parameters": params}
	raw, err := a.call(ctx, http.MethodPost, dashScopeVideoPath, in.Model, payload)
	if err != nil {
		return "", err
	}
	if !dashScopeTaskID.MatchString(raw.Output.TaskID) {
		return "", videoWireError("submit", "百炼未返回有效的视频任务 ID")
	}
	return raw.Output.TaskID, nil
}

func dashScopeVideoEndpoint(model *aimodel.ResolvedModel, path string) (string, error) {
	if model == nil {
		return "", videoWireError("resolve", "视频模型配置缺失")
	}
	if strings.TrimSpace(model.Credential) == "" {
		return "", &RuntimeError{Category: ErrorAuthenticationFailed, Stage: "resolve", Message: "请配置百炼 API Key，并确认与模型和 Endpoint 位于同一地域"}
	}
	u, err := url.Parse(strings.TrimSpace(model.BaseURL))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", &RuntimeError{Category: ErrorInvalidRequest, Stage: "resolve", Message: "百炼 BaseURL 须为 HTTPS 域名根或 compatible-mode 地址，且不含查询参数或凭证"}
	}
	u.Path, u.RawPath = path, ""
	return u.String(), nil
}

// call intentionally bypasses raw provider-body debugging: video_url and media
// are short-lived secrets and must not enter diagnostics or invocation records.
func (a *DashScopeVideoAdapter) call(ctx context.Context, method, path string, model *aimodel.ResolvedModel, payload any) (*dashScopeVideoResponse, error) {
	address, err := dashScopeVideoEndpoint(model, path)
	if err != nil {
		return nil, err
	}
	var body []byte
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, videoWireError("request", "无法编码百炼视频请求")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, videoWireError("request", "百炼视频 Endpoint 无效")
	}
	req.Header.Set("Authorization", "Bearer "+model.Credential)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-DashScope-Async", "enable")
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "provider")
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != address {
		return nil, videoWireError("response", "百炼视频 Endpoint 不允许重定向")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxVideoTaskBody+1))
	if err != nil {
		return nil, videoWireError("response", "无法读取百炼视频任务响应")
	}
	if len(data) > maxVideoTaskBody {
		return nil, videoWireError("response", "百炼视频任务响应超过大小限制")
	}
	var raw dashScopeVideoResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, mediaHTTPError(dashScopeVideoFailure(resp.StatusCode, "", ""), resp, data)
		}
		return nil, videoWireError("response", "百炼视频任务响应格式无效")
	}
	if raw.Code != "" || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mediaHTTPError(dashScopeVideoFailure(resp.StatusCode, raw.Code, raw.Message), resp, data)
	}
	return &raw, nil
}

func (a *DashScopeVideoAdapter) task(ctx context.Context, id string, model *aimodel.ResolvedModel) (*dashScopeVideoResponse, error) {
	if !dashScopeTaskID.MatchString(id) {
		return nil, &RuntimeError{Category: ErrorInvalidRequest, Stage: "poll", Message: "百炼视频任务 ID 无效"}
	}
	raw, err := a.call(ctx, http.MethodGet, "/api/v1/tasks/"+id, model, nil)
	if err == nil && raw.Output.TaskID != "" && raw.Output.TaskID != id {
		return nil, videoWireError("poll", "百炼视频响应任务 ID 不匹配")
	}
	return raw, err
}

func (a *DashScopeVideoAdapter) Poll(ctx context.Context, id string, model *aimodel.ResolvedModel) (VideoTaskStatus, error) {
	raw, err := a.task(ctx, id, model)
	if err != nil {
		return VideoTaskStatus{}, err
	}
	return dashScopeVideoStatus(raw)
}

func dashScopeVideoStatus(raw *dashScopeVideoResponse) (VideoTaskStatus, error) {
	switch raw.Output.Status {
	case "PENDING":
		return VideoTaskStatus{State: VideoQueued}, nil
	case "RUNNING":
		return VideoTaskStatus{State: VideoRunning}, nil
	case "SUCCEEDED":
		return VideoTaskStatus{State: VideoSucceeded}, nil
	case "FAILED":
		e := dashScopeVideoFailure(200, raw.Output.Code, raw.Output.Message)
		e.ProviderCode, e.Parameter, e.ProviderRequestID = safeProviderCode(raw.Output.Code), safeParameter(raw.Output.Param), safeRequestID(raw.RequestID)
		e.Stage = "poll"
		return VideoTaskStatus{State: VideoFailed, Failure: e}, nil
	case "CANCELED", "CANCELLED":
		return VideoTaskStatus{State: VideoFailed, Failure: &RuntimeError{Category: ErrorCancelled, Stage: "poll", Message: "百炼视频任务已取消，请确认后重新提交"}}, nil
	case "UNKNOWN":
		return VideoTaskStatus{State: VideoExpired, Failure: &RuntimeError{Category: ErrorTimeout, Stage: "poll", Message: "百炼视频任务不存在或已超过 24 小时有效期，请重新提交"}}, nil
	default:
		return VideoTaskStatus{}, videoWireError("poll", "百炼返回了无法识别的视频任务状态")
	}
}

func (a *DashScopeVideoAdapter) Fetch(ctx context.Context, id string, model *aimodel.ResolvedModel) (*VideoGenerateResponse, error) {
	// Re-query so the signed URL is never held in runtime state between calls.
	raw, err := a.task(ctx, id, model)
	if err != nil {
		return nil, err
	}
	status, err := dashScopeVideoStatus(raw)
	if err != nil {
		return nil, err
	}
	if status.Failure != nil {
		return nil, status.Failure
	}
	if status.State != VideoSucceeded {
		return nil, videoWireError("fetch", "百炼视频任务尚未成功，不能下载")
	}
	// wan2.7 returns exactly one artifact; duration is already the billed
	// total seconds. SR is a resolution tier, never a token or a multiplier.
	if raw.Usage.VideoCount != nil && *raw.Usage.VideoCount != 1 || raw.Usage.SR != nil && *raw.Usage.SR != 720 && *raw.Usage.SR != 1080 {
		return nil, videoWireError("fetch", "百炼视频数量或分辨率计量无效")
	}
	seconds := raw.Usage.Duration
	if seconds != nil && (*seconds < 0 || *seconds > math.MaxInt32 || math.Trunc(*seconds) != *seconds) {
		return nil, videoWireError("fetch", "百炼视频秒计量无效")
	}
	data, err := a.download(ctx, raw.Output.VideoURL)
	if err != nil {
		return nil, err
	}
	usage := Usage{}
	if seconds != nil {
		value := int64(*seconds)
		usage.VideoSeconds = &value
		usage.Reported = true
	}
	return &VideoGenerateResponse{Model: imageModelSummary("", model), Data: data, MediaType: "video/mp4", Usage: usage}, nil
}

func (a *DashScopeVideoAdapter) download(ctx context.Context, address string) ([]byte, error) {
	if _, err := aimodel.SafeEndpoint(address); err != nil {
		return nil, videoWireError("fetch", "百炼视频下载地址不安全或已失效，请在成功后 24 小时内转存")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, videoWireError("fetch", "百炼视频下载地址无效")
	}
	// No Authorization header is forwarded to the artifact host.
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "fetch")
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != address {
		return nil, videoWireError("fetch", "百炼视频下载不允许重定向")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "fetch", HTTPStatus: resp.StatusCode, Message: "百炼视频下载失败；下载地址有效期为 24 小时，请及时重新查询并转存"}
	}
	if resp.ContentLength > MaxVideoBytes {
		return nil, videoWireError("fetch", "百炼视频超过 256MB 下载限制")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxVideoBytes+1))
	if err != nil {
		return nil, videoWireError("fetch", "百炼视频下载未完成")
	}
	if len(data) > MaxVideoBytes || len(data) < 12 || string(data[4:8]) != "ftyp" {
		return nil, videoWireError("fetch", "百炼视频产物须为大小不超过 256MB 的 MP4 文件")
	}
	return data, nil
}

func videoWireError(stage, message string) *RuntimeError {
	return &RuntimeError{Category: ErrorResponseMismatch, Stage: stage, Message: message}
}

// Only stable categories and curated guidance escape the adapter. Neither the
// raw message nor an unrecognized upstream code may leave the adapter.
func dashScopeVideoFailure(status int, code, message string) *RuntimeError {
	value := strings.ToLower(code + " " + message)
	out := &RuntimeError{Category: ErrorProviderUnavailable, Stage: "provider", Message: "百炼视频服务暂不可用，请稍后重试", Retryable: status >= 500}
	switch {
	case strings.Contains(value, "region") || strings.Contains(value, "workspace") || strings.Contains(value, "endpoint"):
		out.Category, out.Message = ErrorProviderRegionMismatch, "请确认模型、Endpoint 与 API Key 属于同一百炼地域（北京或新加坡），跨地域调用不受支持"
	case status == 401 || strings.Contains(value, "invalidapikey") || strings.Contains(value, "invalid_api_key"):
		out.Category, out.Message = ErrorAuthenticationFailed, "百炼 API Key 无效，请确认密钥、Endpoint 和模型地域一致"
	case status == 403 || strings.Contains(value, "accessdenied") || strings.Contains(value, "forbidden") || strings.Contains(value, "permission") || strings.Contains(value, "notopen") || strings.Contains(value, "not authorized") || strings.Contains(value, "not activated"):
		out.Category, out.Message = ErrorPermissionDenied, "百炼模型未开通或无权限，请在对应地域开通 wan2.7 并授权当前 API Key"
	case status == 404 || strings.Contains(value, "modelnotfound") || strings.Contains(value, "model.not_found") || strings.Contains(value, "model") && strings.Contains(value, "not exist"):
		out.Category, out.Message = ErrorModelNotFound, "未找到百炼模型或任务，请检查模型名称、开通状态和 API Key 地域；任务仅保留 24 小时"
	case strings.Contains(value, "inappropriate") || strings.Contains(value, "safety") || strings.Contains(value, "sensitive") || strings.Contains(value, "datainspection"):
		out.Category, out.Message = ErrorContentFiltered, "百炼内容安全检查未通过，请调整提示词或参考图"
	case status == 429 || strings.Contains(value, "throttl") || strings.Contains(value, "ratelimit"):
		out.Category, out.Message, out.Retryable = ErrorRateLimited, "百炼视频请求限流，请降低并发后重试", true
	case status == 400 || strings.Contains(value, "invalidparam") || strings.Contains(value, "invalidinput") || strings.Contains(value, "invalidimage") || strings.Contains(value, "download"):
		out.Category, out.Message = ErrorInvalidRequest, "百炼视频素材或参数不符合规格：参考图须为 JPEG/PNG/BMP/WEBP、240–8000px、≤20MB；resolution 为 720P/1080P、duration 为 2–15 秒，请同时检查画幅和公网 URL 可访问性"
	}
	return out
}
