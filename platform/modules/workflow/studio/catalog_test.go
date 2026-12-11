package studio

import (
	"context"
	"testing"

	"github.com/yzxingtu2026/ainp/platform/framework/capability"
)

func TestCatalogGroupsKeepFallbackTitleForBlankCapability(t *testing.T) {
	capabilities := capability.NewRegistry()
	if err := capabilities.Register(capability.Capability{ID: "blank"}); err != nil {
		t.Fatal(err)
	}
	catalog := Catalog{Actions: []ActionNode{{ActionID: "blank.noop", Capability: "blank"}}}
	groups := catalogGroups(context.Background(), catalog, capabilities)
	if len(groups) != 1 {
		t.Fatalf("want one group, got %+v", groups)
	}
	if groups[0].Title != "blank" {
		t.Fatalf("blank capability must fall back to its ID, got %q", groups[0].Title)
	}
	if groups[0].Icon != fallbackGroupIcon {
		t.Fatalf("blank capability must fall back to puzzle icon, got %q", groups[0].Icon)
	}
}
