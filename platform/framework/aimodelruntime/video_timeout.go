package aimodelruntime

import (
	"context"
	"fmt"
	"time"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const VideoTaskTimeoutSettingKey = "ai.video_task_timeout_seconds"

// VideoTaskTimeout reads and validates the tenant's background task deadline.
func VideoTaskTimeout(ctx context.Context, provider *setting.Provider) (time.Duration, error) {
	if provider == nil {
		return 0, fmt.Errorf("video task setting provider is required")
	}
	ac, ok := auth.FromContext(ctx)
	if !ok || !ac.Authenticated || ac.TenantID == "" {
		return 0, fmt.Errorf("authenticated tenant context is required")
	}
	effective, err := provider.Get(ctx, ac.TenantID, VideoTaskTimeoutSettingKey)
	if err != nil {
		return 0, err
	}
	seconds, ok := effective.Values["timeout_seconds"].(float64)
	if !ok || seconds < 60 || seconds > 3600 || seconds != float64(int(seconds)) {
		return 0, fmt.Errorf("video task timeout setting is invalid")
	}
	return time.Duration(seconds) * time.Second, nil
}
