// Package webvendor bounds vendor diagnostics before they reach user-facing summaries.
package webvendor

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Message extracts only the vendor's own code/message fields, never the
// raw body, so downstream summaries stay bounded and credential-free.
func Message(raw []byte, key string) (string, string) {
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
	return Sanitize(code, key), Sanitize(message, key)
}

func Sanitize(text, key string) string {
	if key != "" {
		text = strings.ReplaceAll(text, key, "[redacted]")
	}
	text = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
	if len(text) > 200 {
		text = text[:200]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	return text
}

func Detail(status int, code, message string) string {
	detail := "HTTP " + strconv.Itoa(status)
	if code != "" {
		detail += " code=" + code
	}
	if message != "" {
		detail += " message=" + message
	}
	return detail
}
