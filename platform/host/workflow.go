//go:build !ainp_no_workflow

package host

import (
	"github.com/yzxingtu2026/ainp/platform/framework/app"
	"github.com/yzxingtu2026/ainp/platform/modules/workflow"
)

func registerWorkflow(a *app.App) error { return workflow.Register(a) }
