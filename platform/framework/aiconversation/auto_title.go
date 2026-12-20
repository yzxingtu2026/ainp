package aiconversation

import (
	"context"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/setting"
)

const AutoTitleSetting = "ai.conversation_auto_title"

// AutoTitleAlias returns the effective tenant chat alias, or an empty string
// when the optional title task is disabled.
func AutoTitleAlias(ctx context.Context, provider *setting.Provider, tenant string) (string, error) {
	if provider == nil {
		return "", nil
	}
	config, err := provider.GetFresh(ctx, tenant, AutoTitleSetting)
	if err != nil {
		return "", err
	}
	enabled, _ := config.Values["enabled"].(bool)
	if !enabled {
		return "", nil
	}
	alias, _ := config.Values["model_alias"].(string)
	return strings.TrimSpace(alias), nil
}
