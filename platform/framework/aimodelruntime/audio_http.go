package aimodelruntime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/attachment"
)

func audioHTTPClient(client HTTPClient) HTTPClient {
	if client == nil {
		client = &http.Client{Timeout: MaxAudioTimeoutSeconds * time.Second}
	}
	if c, ok := client.(*http.Client); ok {
		copy := *c
		copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		return &copy
	}
	return client
}

func audioParameter(message string) *RuntimeError {
	return &RuntimeError{Category: ErrorInvalidRequest, Stage: "request", Message: message}
}
func audioMismatch(stage string) *RuntimeError {
	return &RuntimeError{Category: ErrorResponseMismatch, Stage: stage, Message: "音频响应无效，请检查模型、输出格式和文件大小。"}
}

func audioRejection(voiceList string) string {
	if voiceList != "" {
		return "请检查语音参数，并从供应商音色列表选择有效音色 " + voiceList
	}
	return "请检查音频提示词、输出格式、采样率及音频参数范围。"
}

// Never pass signed URLs or raw provider errors to the debug body logger.
func postAudio(ctx context.Context, client HTTPClient, address, credential, voiceList string, payload, output any) error {
	resp, err := postMediaJSON(ctx, client, address, credential, payload)
	if err != nil {
		var re *RuntimeError
		if errors.As(err, &re) && (re.HTTPStatus == 400 || re.HTTPStatus == 422) {
			re.Category = ErrorInvalidRequest
			re.Message = audioRejection(voiceList)
		}
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderBody+1))
	if err != nil {
		return imageStageError(classifyTransportError(ctx, err), "response")
	}
	if len(data) > maxProviderBody || json.Unmarshal(data, output) != nil {
		return audioMismatch("response")
	}
	return nil
}

var audioIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,255}$`)

func fetchAudio(ctx context.Context, client HTTPClient, model *aimodel.ResolvedModel, alias, address, mediaType, id string, usage Usage) (*AudioGenerateResponse, error) {
	if usage.InputCharacters != nil && *usage.InputCharacters < 0 || usage.AudioDurationMS != nil && (*usage.AudioDurationMS < 0 || *usage.AudioDurationMS > 360000) {
		return nil, audioMismatch("response")
	}
	if !audioIDPattern.MatchString(id) {
		id = ""
	}
	out := &AudioGenerateResponse{Model: imageModelSummary(alias, model), Usage: usage, GeneratedAudio: GeneratedAudio{MediaType: mediaType, ProviderRequestID: id}}
	if usage.InputCharacters != nil {
		out.Characters = *usage.InputCharacters
	}
	if usage.AudioDurationMS != nil {
		out.DurationMS = *usage.AudioDurationMS
	}
	// Generation may already be billed even when the artifact cannot be fetched.
	// Return metadata to the invocation recorder, never a partial byte stream.
	if address == "" {
		return out, audioMismatch("response")
	}
	data, err := downloadAudio(ctx, client, address, mediaType)
	if err != nil {
		return out, err
	}
	out.Data = data
	return out, nil
}

func downloadAudio(ctx context.Context, client HTTPClient, address, expected string) ([]byte, error) {
	if u, err := url.Parse(address); err == nil && u.Scheme == "http" {
		// Provider-signed artifact links are occasionally issued as plain HTTP.
		// Force TLS before the public-host guard; hosts without HTTPS still fail.
		u.Scheme = "https"
		address = u.String()
	}
	if _, err := aimodel.SafeEndpoint(address); err != nil {
		return nil, audioMismatch("download")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, audioMismatch("download")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "download")
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != address {
		return nil, audioMismatch("download")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, mediaDownloadError(resp, "download")
	}
	typ, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || resp.ContentLength > attachment.DefaultAudioSizeBytes {
		return nil, audioMismatch("download")
	}
	switch typ {
	case "audio/x-wav", "audio/wave":
		typ = "audio/wav"
	case "audio/mp3":
		typ = "audio/mpeg"
	case "application/ogg":
		typ = "audio/ogg"
	}
	if typ != expected && typ != "application/octet-stream" {
		return nil, audioMismatch("download")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, attachment.DefaultAudioSizeBytes+1))
	if err != nil {
		return nil, imageStageError(classifyTransportError(ctx, err), "download")
	}
	if len(data) == 0 || len(data) > attachment.DefaultAudioSizeBytes {
		return nil, audioMismatch("download")
	}
	// Raw PCM has no container header. Only accept it on an explicit PCM request.
	if expected == "audio/pcm" {
		if len(data)%2 != 0 || attachment.GeneratedAudioMIME(data) != "" || strings.HasPrefix(http.DetectContentType(data), "text/") {
			return nil, audioMismatch("download")
		}
	} else if attachment.GeneratedAudioMIME(data) != expected {
		return nil, audioMismatch("download")
	}
	return data, nil
}
