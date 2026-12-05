package tests

import (
	"context"

	"github.com/yzxingtu2026/ainp/platform/framework/aimodel"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter"
	"github.com/yzxingtu2026/ainp/platform/framework/einoadapter/fixture"
)

type migratedRuntimeModelFactory struct{ source fixture.LegacySource }

func (f migratedRuntimeModelFactory) NewChatModel(context.Context, string, ...aimodel.Feature) (einoadapter.ChatModel, error) {
	return fixture.NewLegacyStreamBridge(f.source), nil
}
