package workflow

import (
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow/studio"
)

func Register(a *app.App) error { return studio.Register(a) }
