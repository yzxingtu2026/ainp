package runners

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

// redactPrefix withholds suffixes that may become a secret in the next frame.
// It matches longest secrets first; neither complete nor partial credentials
// enter the live stream, including when a secret spans several frames.
func redactPrefix(text string, secrets []string, final bool) (string, string) {
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	var out strings.Builder
	for len(text) > 0 {
		matched, partial := false, false
		for _, secret := range secrets {
			if secret == "" {
				continue
			}
			if strings.HasPrefix(text, secret) {
				out.WriteString("[REDACTED]")
				text = text[len(secret):]
				matched = true
				break
			}
			if strings.HasPrefix(secret, text) {
				partial = true
			}
		}
		if matched {
			continue
		}
		if partial {
			if final {
				out.WriteString("[REDACTED]")
				text = ""
			}
			break
		}
		_, n := utf8.DecodeRuneInString(text)
		out.WriteString(text[:n])
		text = text[n:]
	}
	return out.String(), text
}
func (s *Service) acceptOutput(ctx context.Context, tx *gorm.DB, row *Job, stream, data string, final bool) error {
	payload, err := s.payload(ctx, row)
	if err != nil {
		return err
	}
	pending := map[string]string{}
	if row.PendingCipher != "" {
		plain, err := s.jobs.Cipher.Decrypt(ctx, row.PendingCipher, s.jobAAD(ctx, row.ID, "pending"))
		if err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(plain), &pending); err != nil {
			return err
		}
	}
	secrets := make([]string, 0, len(payload.Env))
	for _, value := range payload.Env {
		if value != "" {
			secrets = append(secrets, value)
		}
	}
	safe, tail := redactPrefix(pending[stream]+data, secrets, final)
	// PostgreSQL text/jsonb cannot encode U+0000. Only the live projection
	// uses an escaped representation. The retained frame is bytea.
	safe = strings.ReplaceAll(safe, "\x00", `\u0000`)
	pending[stream] = tail
	encoded, _ := json.Marshal(pending)
	row.PendingCipher, err = s.jobs.Cipher.Encrypt(ctx, string(encoded), s.jobAAD(ctx, row.ID, "pending"))
	if err != nil {
		return err
	}
	if err = tx.Model(row).Update("pending_cipher", row.PendingCipher).Error; err != nil {
		return err
	}
	if safe == "" {
		return nil
	}
	if stream == "stdout" {
		row.Stdout = boundedSummary(row.Stdout + safe)
	} else {
		row.Stderr = boundedSummary(row.Stderr + safe)
	}
	if err = tx.Model(row).Select("stdout", "stderr").Updates(row).Error; err != nil {
		return err
	}
	return s.appendJobEvent(tx, row, JobEvent{Stream: stream, Data: safe})
}
func boundedSummary(text string) string {
	if len(text) <= summaryBytes {
		return text
	}
	text = text[:summaryBytes]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}
func (s *Service) flushOutput(ctx context.Context, tx *gorm.DB, row *Job) error {
	for _, stream := range []string{"stdout", "stderr"} {
		if err := s.acceptOutput(ctx, tx, row, stream, "", true); err != nil {
			return err
		}
	}
	return nil
}
