package aimemory

import (
	"regexp"
	"strings"
)

// Match credential and identifier shapes, never the topic of a conversation.
// A field name by itself (e.g. token usage) does not supply a secret.
var sensitiveValue = regexp.MustCompile(`(?i)(?:密码|口令|密钥|私钥|验证码|动态码|银行卡|身份证|病历|诊断|手机号|令牌|授权码|\b(?:password|passwd|passcode|secret|credential|token|api[ _-]?key|private[ _-]?key|verification code|otp|pin)\b)["']?\s*(?:[:：=]|为|是)\s*\S|(?:密码|口令|密钥|私钥|验证码|动态码|令牌|授权码|\b(?:password|passwd|passcode|secret|credential|api[ _-]?key|otp|pin)\b)[ \t]+\S|\bbearer\s+\S|[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}|\b[0-9]{6,}\b|\b(?:sk|ghp|gho|github_pat|xox[baprs])[-_][a-z0-9_-]+|eyJ[a-zA-Z0-9_-]+\.|-----BEGIN|[A-Za-z0-9+/=_-]{32,}`)

func UnsafeText(text string) bool {
	return strings.ContainsRune(text, 0) || sensitiveValue.MatchString(text)
}
func HistoryTextAllowed(text string) bool { return !UnsafeText(text) }
