package aimodelruntime

import "strings"

const ArkModelNotEnabledSummary = "Seedance 模型尚未开通，请在方舟控制台开通；2.5/2.0 要求账户余额 >200 元，或购买符合要求的节省计划/资源包。"

// Only static guidance is returned. Provider messages are inspected in memory,
// never copied into errors, logs, invocations or events.
func classifyArkVideoError(status int, provider *arkVideoError, stage string) *RuntimeError {
	e := &RuntimeError{Category: ErrorProviderUnavailable, Stage: stage, Message: "方舟视频任务失败，请稍后重试或联系管理员检查服务状态。"}
	if status != 0 {
		*e = *classifyHTTPStatus(status).(*RuntimeError)
		e.Stage = stage
		e.Message = "方舟视频请求失败，请检查供应商配置或稍后重试。"
	}
	code, message := "", ""
	if provider != nil {
		e.ProviderCode = safeProviderCode(provider.Code)
		e.Parameter = safeParameter(provider.Param)
		e.ProviderRequestID = safeRequestID(provider.RequestID)
		code, message = strings.ToLower(provider.Code), strings.ToLower(provider.Message)
	}
	switch {
	case strings.Contains(code, "face"), strings.Contains(message, "real person"), strings.Contains(message, "real human"), strings.Contains(message, "human face"), strings.Contains(message, "人脸"):
		e.Category, e.Retryable = ErrorContentFiltered, false
		e.Message = "Seedance 2.5/2.0 不支持直接上传含真人人脸的参考素材，请更换无真人人脸素材，或使用方舟平台授权机制。"
	case strings.Contains(code, "modelnotopen"), strings.Contains(code, "modelnotactivated"), strings.Contains(code, "modelnotenabled"), strings.Contains(code, "accessdenied.model"), strings.Contains(message, "not activated"), strings.Contains(message, "not enabled"), strings.Contains(message, "未开通"):
		e.Category, e.Retryable, e.ProviderCode = ErrorPermissionDenied, false, "ark_model_not_enabled"
		e.Message = ArkModelNotEnabledSummary
	case strings.HasPrefix(code, "invalidparameter"), strings.HasPrefix(code, "missingparameter"):
		e.Category, e.Retryable = ErrorInvalidRequest, false
		e.Message = "视频参数与 Seedance 模型档位或任务类型不符，请检查 resolution、duration、ratio 和参考图角色；2.5 首帧/首尾帧仅支持 adaptive。"
	case strings.Contains(code, "sensitive"), strings.Contains(code, "contentfilter"), strings.Contains(code, "risk"):
		e.Category, e.Retryable = ErrorContentFiltered, false
		e.Message = "视频素材或提示词未通过安全审核，请调整内容后重试。"
	case strings.Contains(code, "expired"):
		e.Category, e.Retryable = ErrorTimeout, false
		e.Message = "视频任务已过期，请重新提交；可缩短时长或降低分辨率。"
	}
	return e
}
