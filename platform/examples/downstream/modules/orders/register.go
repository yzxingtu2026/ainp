package orders

import (
	"context"
	"encoding/json"
	"io"

	downstreami18n "example.com/ainp-downstream/i18n"
	downstreammigrations "example.com/ainp-downstream/migrations"
	"example.com/ainp-downstream/modules/orders/catalog"
	downstreamprompts "example.com/ainp-downstream/prompts"
	"github.com/yzxingtu2026/ainp/platform/framework/aiagent"
	"github.com/yzxingtu2026/ainp/platform/framework/aitool"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/framework/export"
	"github.com/yzxingtu2026/ainp/platform/host"
	platformmigrations "github.com/yzxingtu2026/ainp/platform/migrations"
)

type Module struct{}

func (Module) ID() string { return ModuleID }

func (Module) Prepare(application *app.App) error {
	return catalog.Prepare(application)
}

func (Module) Register(application *app.App) error {
	if err := application.RegisterExporter(jsonLinesExporter{}); err != nil {
		return err
	}
	return catalog.Register(application, catalog.Config{
		ModuleID:       ModuleID,
		CapabilityID:   CapabilityID,
		AgentPromptKey: AgentPromptKey,
	})
}

// jsonLinesExporter shows how a downstream module adds a format without changing the platform.
type jsonLinesExporter struct{}

func (jsonLinesExporter) Format() string      { return "jsonl" }
func (jsonLinesExporter) ContentType() string { return "application/x-ndjson" }

func (jsonLinesExporter) Export(ctx context.Context, output io.Writer, rows export.RowIterator) error {
	encoder := json.NewEncoder(output)
	for {
		row, ok, err := rows.Next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if err := encoder.Encode(row); err != nil {
			return err
		}
	}
}

func (Module) MigrationSource() platformmigrations.Source {
	return platformmigrations.Source{Owner: ModuleID, FS: downstreammigrations.FS()}
}

func (Module) RuntimeAssets() host.RuntimeAssets {
	return host.RuntimeAssets{Prompts: downstreamprompts.FS(), I18n: downstreami18n.FS()}
}

func (Module) AgentContractContributions() []aiagent.ContractContribution {
	return []aiagent.ContractContribution{{
		TargetKey:                 "system.operations",
		TargetVersion:             "1.0.0",
		AllowedToolCapabilities:   []string{CapabilityID},
		BaseInstructionsPromptKey: AgentPromptKey,
		BaseInstructionsVersion:   "1.0.0",
	}}
}

func (Module) ToolSlots() []aitool.RuntimeSlot {
	return []aitool.RuntimeSlot{catalog.SummarySlot{}}
}
