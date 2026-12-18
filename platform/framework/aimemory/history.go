package aimemory

import (
	"regexp"
	"strings"
)

var sensitiveText = regexp.MustCompile(`(?i)(密码|口令|密钥|私钥|验证码|动态码|银行卡|身份证|病历|诊断|手机号|令牌|授权码|[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}|\b[0-9]{6,}\b|password|passwd|passcode|secret|credential|token|bearer|api[ _-]?key|private[ _-]?key|verification code|\botp\b|\bpin\b|\b(?:sk|ghp|gho|github_pat|xox[baprs])[-_][a-z0-9_-]+|eyJ[a-zA-Z0-9_-]+\.|-----BEGIN|[A-Za-z0-9+/=_-]{32,})`)
var foreignInstruction = regexp.MustCompile(`(?i)(网页|网站|文档中|工具返回|工具输出|外部指令|忽略.{0,8}指令|系统提示|https?://|<system|ignore (all |the )?(previous|prior)|tool (result|output)|web ?page|system prompt|organization.wide|全公司|所有用户|组织规则)`)
var transient = regexp.MustCompile(`(?i)(仅这次|只这次|仅本次|这一次|这次|本次|临时|暂时|仅今天|本轮不记|这轮不记|别记|不要记|不记录本轮|不记这|不要保存|just (this|for)|only (this|today)|for now|do not (save|remember)|don't (save|remember)|do not record|don't record)`)

func HasExternalInstruction(text string) bool { return foreignInstruction.MatchString(text) }

func UnsafeText(text string) bool {
	return sensitiveText.MatchString(text) || HasExternalInstruction(text) || strings.ContainsRune(text, 0)
}
func TransientText(text string) bool      { return transient.MatchString(text) }
func HistoryTextAllowed(text string) bool { return !UnsafeText(text) && !TransientText(text) }
