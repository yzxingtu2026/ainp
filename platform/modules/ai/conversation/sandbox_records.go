package conversation

import (
	"context"
	"encoding/json"
	"errors"

	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"gorm.io/gorm"
)

func (s *AgentRuntimeService) PopulateJobRecord(ctx context.Context, record *protocol.JobRecord, legacy map[int64]protocol.Event) error {
	var run AgentRun
	db := s.db.WithContext(ctx)
	err := db.Select("id", "agent_version_id").Where("id = ?", record.RunID).First(&run).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	record.VersionID = run.AgentVersionID
	record.TriggerSource = "agent"
	if legacy == nil {
		return nil
	}
	var events []AgentRunEvent
	if err := db.Where("run_id = ? AND type = ? AND payload->>'job_id' = ?", record.RunID, protocol.JobOutputEvent, record.ID).
		Order("sequence").Find(&events).Error; err != nil {
		return err
	}
	for _, row := range events {
		var event protocol.Event
		if json.Unmarshal(row.Payload, &event) == nil && event.JobID == record.ID && event.Sequence > 0 && (event.Stream == "stdout" || event.Stream == "stderr") {
			legacy[event.Sequence] = event
		}
	}
	return nil
}
