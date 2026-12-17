package logging

import (
	"context"
	"log/slog"
	"os"
	"regexp"
	"time"
)

var (
	privateDSN        = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|redis[s]?|mongodb(?:\+srv)?)://[^\s"'<>]+`)
	privateUserInfo   = regexp.MustCompile(`(?i)(https?://)[^\s/"']+@`)
	privateAuth       = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]+`)
	privateCredential = regexp.MustCompile(`(?i)(?:["']?(?:[a-z0-9_-]*(?:password|token|secret|api[_-]?key)|authorization|cookie|dsn|connection_string)["']?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s,;]+)`)
	privateKey        = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]+`)
)

func privateText(value string) string {
	value = privateDSN.ReplaceAllString(value, "[redacted DSN]")
	value = privateUserInfo.ReplaceAllString(value, "${1}[redacted]@")
	value = privateAuth.ReplaceAllString(value, "${1} ***")
	value = privateCredential.ReplaceAllString(value, "[redacted credential]")
	value = privateKey.ReplaceAllString(value, "***")
	return value
}

// PrivateError writes a bounded record only to the separately permissioned
// diagnostic file. The return value may be logged through the ordinary sink.
func PrivateError(ctx context.Context, message string, cause error, attrs ...any) string {
	path := os.Getenv("AINP_TURN_ERROR_LOG")
	if path == "" {
		return "disabled"
	}
	file, err := openPrivateLog(path)
	if err != nil {
		return "unavailable"
	}
	defer file.Close()
	log := slog.NewJSONHandler(file, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if a.Value.Kind() == slog.KindString {
			a.Value = slog.StringValue(privateText(a.Value.String()))
		}
		return sanitizeAttr(groups, a)
	}})
	record := slog.NewRecord(time.Now(), slog.LevelError, message, 0)
	record.Add(attrs...)
	record.Add("cause", cause.Error())
	if err := log.Handle(ctx, record); err != nil {
		return "unavailable"
	}
	return "written"
}
