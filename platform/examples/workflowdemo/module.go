// Package workflowdemo is a downstream Host module used by both API and Worker.
package workflowdemo

import (
	"github.com/yzxingtu2026/ainp/platform/examples/workflowdemo/echo"
	"github.com/yzxingtu2026/ainp/platform/framework/app"
)

type Module struct{}

func (Module) ID() string { return "demo" }

func (m Module) Register(a *app.App) error { return echo.Register(a, m.ID()) }
