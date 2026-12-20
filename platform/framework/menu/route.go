package menu

import (
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

// ResolveRoute checks unambiguous component identity and the entire visible parent chain.
func (r *Registry) ResolveRoute(name string, realm auth.Realm, hasPermission func(string) bool) (Menu, bool) {
	var matched Menu
	for _, item := range r.List() {
		if r.RouteName(item) == name {
			if matched.ID != "" {
				return Menu{}, false
			}
			matched = item
		}
	}
	if hasPermission == nil {
		hasPermission = func(string) bool { return false }
	}
	visible := map[string]Menu{}
	for _, item := range r.TreeForUser(realm, hasPermission) {
		visible[item.ID] = item
	}
	_, ok := visible[matched.ID]
	return matched, ok && hasCompleteParentChain(matched, visible)
}

// RouteName mirrors the admin menu projection's toViewKey/toFirstLevelName.
// Component keys belong to the frontend page registry, including downstream owners.
func (r *Registry) RouteName(item Menu) string {
	if item.Type != TypeMenu {
		return ""
	}
	source := strings.TrimSpace(item.Component)
	if source == "" {
		source = item.ID
	}
	if source == "" || strings.Contains(source, "://") || strings.Contains(source, "..") || strings.HasPrefix(source, "//") {
		return ""
	}
	key := strings.TrimPrefix(strings.TrimPrefix(source, "/"), "view.")
	key = strings.NewReplacer("/", "_", ".", "_").Replace(key)
	if strings.Contains(key, "_") {
		return key
	}
	root := item
	seen := map[string]bool{item.ID: true}
	for root.ParentID != "" {
		parent, ok := r.items[root.ParentID]
		if !ok || seen[parent.ID] {
			return ""
		}
		seen[parent.ID] = true
		root = parent
	}
	first := strings.Split(strings.Trim(root.Path, "/"), "/")[0]
	if first == "" || strings.Contains(first, "_") {
		first = strings.ReplaceAll(strings.Split(root.ID, ".")[0], "_", "")
	}
	return first + "_" + key
}
