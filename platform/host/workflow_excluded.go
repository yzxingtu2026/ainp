//go:build ainp_no_workflow

package host

import "github.com/yzxingtu2026/ainp/platform/framework/app"

func registerWorkflow(*app.App) error { return nil }
