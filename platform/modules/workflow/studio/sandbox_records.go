package studio

import (
	"context"
	"errors"

	protocol "github.com/yzxingtu2026/ainp/platform/framework/sandboxrunner"
	"github.com/yzxingtu2026/ainp/platform/framework/workflow"
	"gorm.io/gorm"
)

func (s *Service) PopulateJobRecord(ctx context.Context, record *protocol.JobRecord, _ map[int64]protocol.Event) error {
	record.ScriptKind = "workflow_source"
	record.ScriptLanguage = ""
	db := s.db.WithContext(ctx)
	var run WorkflowRun
	if err := db.Where("id = ?", record.WorkflowRunID).First(&run).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	record.WorkflowID, record.VersionID, record.TriggerSource = run.WorkflowID, run.VersionID, run.TriggerSource
	var node WorkflowNodeRun
	if err := db.Where("id = ? AND run_id = ?", record.NodeRunID, run.ID).First(&node).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	record.NodeID = node.NodeID
	var graph workflow.Graph
	if run.GraphSnapshot != nil {
		graph = *run.GraphSnapshot
	} else {
		var version WorkflowVersion
		if err := db.Where("id = ? AND workflow_id = ?", run.VersionID, run.WorkflowID).First(&version).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		graph = version.GraphJSON
	}
	if node.ParentRunID != nil {
		var parent WorkflowNodeRun
		if err := db.Where("id = ? AND run_id = ?", *node.ParentRunID, run.ID).First(&parent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		containers := graph.Nodes
		graph = workflow.Graph{}
		for _, candidate := range containers {
			if candidate.ID == parent.NodeID && candidate.Type == "iteration" {
				config, err := workflow.ReadIteration(candidate)
				if err != nil {
					return err
				}
				graph = config.Graph
				break
			}
		}
	}
	for _, candidate := range graph.Nodes {
		if candidate.ID == node.NodeID && candidate.Type == "script" {
			source, sourceOK := candidate.Config["source"].(string)
			language, languageOK := candidate.Config["language"].(string)
			if language == "node" {
				language = "javascript"
			}
			record.ScriptSource, record.ScriptLanguage = source, language
			record.SourceAvailable = sourceOK && languageOK
			break
		}
	}
	return nil
}
