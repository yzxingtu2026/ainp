package runners

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/i18n"
	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
)

func (s *Service) jobRecord(ctx context.Context, row Job) (protocol.JobRecord, error) {
	record := protocol.JobRecord{Receipt: row.Receipt, ScriptKind: "agent_command", ScriptLanguage: "shell"}
	// Localize the management projection only. Persisted events and retained
	// commands, source and output must stay byte-for-byte unchanged.
	lang := i18n.FromCtx(ctx)
	switch {
	case row.FailureCategory == protocol.ExecutionFailed && row.ExitCode != nil:
		record.Summary = executionSummary(lang, *row.ExitCode)
	case row.FailureCategory != "":
		if message := i18n.T(lang, row.FailureCategory); message != row.FailureCategory {
			record.Summary = message
		}
	case row.Status == protocol.Completed:
		record.Summary = i18n.T(lang, "runner.job_completed")
	}
	if row.CommandFull != nil {
		record.CommandFull, record.CommandAvailable = string(row.CommandFull), true
	} else if row.PayloadCipher != "" {
		payload, err := s.payload(ctx, &row)
		if err == nil {
			record.CommandFull, record.CommandAvailable = payload.Command, true
		}
	}
	record.OutputLegacy = row.StdoutFull == nil || row.StderrFull == nil
	// Both stores use the same (job, sequence) identity. Local events cover
	// workflow jobs and delivery lag, Run events also survive a missing local row.
	var legacy map[int64]protocol.Event
	if record.OutputLegacy {
		legacy = make(map[int64]protocol.Event)
		var events []JobEvent
		if err := s.db.WithContext(ctx).Where("job_id = ? AND stream IN ?", row.ID, []string{"stdout", "stderr"}).Find(&events).Error; err != nil {
			return record, err
		}
		for _, event := range events {
			legacy[event.Sequence] = protocol.Event{Stream: event.Stream, Data: event.Data}
		}
	}
	if provider, ok := s.events(row.OwnerType).(protocol.JobRecordProvider); ok {
		if err := provider.PopulateJobRecord(ctx, &record, legacy); err != nil {
			return record, err
		}
	}
	if record.OutputLegacy {
		var stdout, stderr strings.Builder
		for _, sequence := range slices.Sorted(maps.Keys(legacy)) {
			event := legacy[sequence]
			switch event.Stream {
			case "stdout":
				stdout.WriteString(event.Data)
			case "stderr":
				stderr.WriteString(event.Data)
			}
		}
		record.StdoutFull, record.StderrFull = stdout.String(), stderr.String()
	}
	if row.StdoutFull != nil {
		record.StdoutFull = string(row.StdoutFull)
	}
	if row.StderrFull != nil {
		record.StderrFull = string(row.StderrFull)
	}
	return record, nil
}
