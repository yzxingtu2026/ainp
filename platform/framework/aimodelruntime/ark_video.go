package aimodelruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
)

const maxVideoBytes = 256 << 20
const arkVideoTasksPath = "/contents/generations/tasks"

// ArkVideoAdapter never logs raw responses, reference images or signed URLs.
// It performs one provider query per Poll and downloads only during Fetch.
type ArkVideoAdapter struct{ Client HTTPClient }

func NewArkVideoAdapter(client HTTPClient) *ArkVideoAdapter {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &ArkVideoAdapter{Client: client}
}

func (a *ArkVideoAdapter) Submit(ctx context.Context, in VideoAdapterRequest) (string, error) {
	if err := in.Request.Validate(); err != nil {
		return "", err
	}
	if in.Model == nil {
		return "", arkVideoParameterError("视频模型配置不可用。")
	}
	if detectVideoProfile(in.Model) != "ark" {
		return "", arkVideoParameterError("方舟视频代理端点须显式设置 config.video_profile=ark。")
	}
	intent, err := PrepareVideoIntent(in.Request, in.Model)
	if err != nil {
		return "", err
	}
	content := []any{map[string]any{"type": "text", "text": intent.Prompt}}
	for _, ref := range intent.References {
		address, err := videoReferenceURL(ref)
		if err != nil {
			return "", err
		}
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]string{"url": address}, "role": ref.Role})
	}
	payload := map[string]any{"model": in.Model.RemoteModelID, "content": content, "generate_audio": *intent.GenerateAudio, "watermark": *intent.Watermark}
	if intent.Resolution != "" {
		payload["resolution"] = intent.Resolution
	}
	if intent.Ratio != "" {
		payload["ratio"] = intent.Ratio
	}
	if intent.Duration != 0 {
		payload["duration"] = intent.Duration
	}
	var result arkVideoTask
	if err := a.request(ctx, in.Model, "", payload, "submit", &result); err != nil {
		return "", err
	}
	if !validArkTaskID(result.ID) {
		return "", arkVideoResponseError("方舟未返回有效的视频任务 ID。")
	}
	if result.Error != nil {
		return "", classifyArkVideoError(0, result.Error, "submit")
	}
	return result.ID, nil
}

type arkVideoError struct {
	Param     string `json:"param"`
	RequestID string `json:"request_id"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

type arkVideoTask struct {
	ID           string         `json:"id"`
	Status       VideoTaskState `json:"status"`
	OutputFormat string         `json:"output_format"`
	Content      struct {
		VideoURL string `json:"video_url"`
	} `json:"content"`
	Usage struct {
		CompletionTokens *int64 `json:"completion_tokens"`
		TotalTokens      *int64 `json:"total_tokens"`
	} `json:"usage"`
	Error *arkVideoError `json:"error"`
}

func validArkTaskID(id string) bool {
	return len(id) > 0 && len(id) <= 256 && id != "." && id != ".." && !strings.ContainsAny(id, "/\\?#% \t\r\n")
}

func (a *ArkVideoAdapter) task(ctx context.Context, id string, model *aimodel.ResolvedModel, stage string) (*arkVideoTask, error) {
	if !validArkTaskID(id) {
		return nil, arkVideoParameterError("视频任务 ID 无效。")
	}
	var result arkVideoTask
	if err := a.request(ctx, model, id, nil, stage, &result); err != nil {
		return nil, err
	}
	if result.ID != id {
		return nil, arkVideoResponseError("方舟返回的视频任务 ID 不匹配。")
	}
	return &result, nil
}

func arkVideoStatus(task *arkVideoTask) (VideoTaskStatus, error) {
	status := VideoTaskStatus{State: task.Status}
	switch task.Status {
	case VideoQueued, VideoRunning, VideoSucceeded:
		if task.Error != nil {
			status.State = VideoFailed
			status.Failure = classifyArkVideoError(0, task.Error, "poll")
		}
	case VideoFailed:
		status.Failure = classifyArkVideoError(0, task.Error, "poll")
	case VideoCancelled:
		status.Failure = &RuntimeError{Category: ErrorCancelled, Stage: "poll", Message: "视频任务已取消，请重新提交。"}
	case VideoExpired:
		status.Failure = &RuntimeError{Category: ErrorTimeout, Stage: "poll", Message: "视频任务已过期，请重新提交；若经常超时，请缩短时长或降低分辨率。"}
	default:
		return status, arkVideoResponseError("方舟返回了未知的视频任务状态。")
	}
	return status, nil
}

func (a *ArkVideoAdapter) Poll(ctx context.Context, id string, model *aimodel.ResolvedModel) (VideoTaskStatus, error) {
	task, err := a.task(ctx, id, model, "poll")
	if err != nil {
		return VideoTaskStatus{}, err
	}
	return arkVideoStatus(task)
}

func (a *ArkVideoAdapter) Fetch(ctx context.Context, id string, model *aimodel.ResolvedModel) (*VideoGenerateResponse, error) {
	task, err := a.task(ctx, id, model, "fetch")
	if err != nil {
		return nil, err
	}
	status, err := arkVideoStatus(task)
	if err != nil {
		return nil, err
	}
	if status.Failure != nil {
		return nil, status.Failure
	}
	if status.State != VideoSucceeded {
		return nil, arkVideoResponseError("视频任务尚未成功，不能下载。")
	}
	mediaType := ""
	switch task.OutputFormat {
	case "mp4", "": // Seedance 2.0 omits output_format and always produces MP4.
		mediaType = "video/mp4"
	case "mov":
		mediaType = "video/quicktime"
	default:
		return nil, arkVideoResponseError("方舟返回了不支持的视频格式。")
	}
	if task.Usage.CompletionTokens != nil && *task.Usage.CompletionTokens < 0 || task.Usage.TotalTokens != nil && *task.Usage.TotalTokens < 0 {
		return nil, arkVideoResponseError("方舟视频 token 用量无效。")
	}
	data, err := a.download(ctx, task.Content.VideoURL, mediaType)
	if err != nil {
		return nil, err
	}
	usage := Usage{OutputTokens: task.Usage.CompletionTokens, TotalTokens: task.Usage.TotalTokens}
	if usage.OutputTokens != nil {
		usage.InputTokens = int64ptr(0)
		if usage.TotalTokens == nil {
			usage.TotalTokens = int64ptr(*usage.OutputTokens)
		}
	}
	usage.Reported = usage.OutputTokens != nil || usage.TotalTokens != nil
	return &VideoGenerateResponse{Data: data, MediaType: mediaType, Usage: usage}, nil
}

// This bounded decoder deliberately bypasses shared raw-provider debug logging.
func (a *ArkVideoAdapter) request(ctx context.Context, model *aimodel.ResolvedModel, id string, payload any, stage string, target any) error {
	if model == nil || strings.TrimSpace(model.RemoteModelID) == "" {
		return arkVideoParameterError("视频模型配置不可用。")
	}
	if strings.TrimSpace(model.Credential) == "" {
		return &RuntimeError{Category: ErrorAuthenticationFailed, Stage: stage, Message: "请配置方舟 API Key。"}
	}
	base := aimodel.NormalizeEndpoint(model.BaseURL)
	u, err := url.ParseRequestURI(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return arkVideoParameterError("请配置有效的 HTTPS 方舟端点（包含 /api/v3）。")
	}
	address, method := endpoint(base, arkVideoTasksPath), http.MethodGet
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return arkVideoParameterError("无法编码视频请求。")
		}
		if len(encoded) > 64<<20 {
			return &RuntimeError{Category: ErrorInputTooLarge, Stage: "request", Message: "方舟视频请求体不可超过 64 MiB，请减少参考图片大小或使用公网 URL。"}
		}
		body, method = bytes.NewReader(encoded), http.MethodPost
	} else {
		address += "/" + id
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return arkVideoParameterError("视频请求地址无效。")
	}
	req.Header.Set("Authorization", "Bearer "+model.Credential)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.Client.Do(req)
	if err != nil {
		return imageStageError(classifyTransportError(ctx, err), stage)
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != address {
		return arkVideoResponseError("方舟视频 API 不允许重定向。")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody+1))
	if err != nil {
		return &RuntimeError{Category: ErrorProviderUnavailable, Stage: stage, Message: "读取方舟视频任务响应失败。", Retryable: true}
	}
	if len(data) > maxProviderBody {
		return arkVideoResponseError("方舟视频任务响应超过大小限制。")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var envelope struct {
			Error *arkVideoError `json:"error"`
		}
		_ = json.Unmarshal(data, &envelope)
		return mediaHTTPError(classifyArkVideoError(resp.StatusCode, envelope.Error, stage), resp, data)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return arkVideoResponseError("方舟视频任务响应格式无效。")
	}
	return nil
}

func arkVideoResponseError(message string) *RuntimeError {
	return &RuntimeError{Category: ErrorResponseMismatch, Stage: "response", Message: message}
}

func (a *ArkVideoAdapter) download(ctx context.Context, address, mediaType string) ([]byte, error) {
	if _, err := aimodel.SafeEndpoint(address); err != nil {
		return nil, arkVideoResponseError("视频下载地址须为 HTTPS 公网 URL。")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, arkVideoResponseError("视频下载地址无效。")
	}
	// No provider Authorization header is sent to the artifact host.
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "fetch")
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != address {
		return nil, arkVideoResponseError("视频下载不允许重定向。")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			return nil, &RuntimeError{Category: ErrorTimeout, Stage: "fetch", HTTPStatus: resp.StatusCode, Message: "视频下载链接可能已超过 24 小时有效期或 100 次下载上限，请重新生成。"}
		}
		return nil, mediaDownloadError(resp, "fetch")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxVideoBytes+1))
	if err != nil {
		return nil, &RuntimeError{Category: ErrorProviderUnavailable, Stage: "fetch", Message: "视频下载失败，请重新生成。", Retryable: true}
	}
	if len(data) < 12 || len(data) > maxVideoBytes || string(data[4:8]) != "ftyp" {
		return nil, arkVideoResponseError("下载内容不是受支持的视频或超过 256 MiB。")
	}
	if mediaType == "video/quicktime" && string(data[8:12]) != "qt  " || mediaType == "video/mp4" && string(data[8:12]) == "qt  " {
		return nil, arkVideoResponseError("视频内容与方舟 output_format 不匹配。")
	}
	return data, nil
}
