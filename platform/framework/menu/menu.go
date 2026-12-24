package menu

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/auth"
)

const (
	maxNavigationDescriptionLength = 240
	maxNavigationTermLength        = 80
	maxNavigationTerms             = 20
	maxNavigationHelpRefLength     = 160
)

var navigationI18nKeyPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

// NavigationMetadata enriches a Menu registry entry for navigation search.
// Searchable is only required for hidden menus; ordinary menu nodes are searchable by default.
type NavigationMetadata struct {
	Searchable     *bool    `json:"searchable,omitempty"`
	Description    string   `json:"description,omitempty"`
	DescriptionKey string   `json:"description_key,omitempty"`
	Keywords       []string `json:"keywords,omitempty"`
	KeywordKeys    []string `json:"keyword_keys,omitempty"`
	UseCases       []string `json:"use_cases,omitempty"`
	UseCaseKeys    []string `json:"use_case_keys,omitempty"`
	HelpRef        string   `json:"help_ref,omitempty"`
}

const (
	TypeDirectory = "directory"
	TypeMenu      = "menu"
	TypeButton    = "button"

	PlacementDefault          = ""
	PlacementGlobalAILauncher = "global_ai_launcher"
)

// Menu zones partition top-level navigation: overview pins to the top,
// business is the default for downstream menus, platform holds the built-in
// framework groups, and demo stays last in showcase builds only.
const (
	ZoneOverview = "overview"
	ZoneBusiness = "business"
	ZonePlatform = "platform"
	ZoneDemo     = "demo"
)

var zoneRanks = map[string]int{
	ZoneOverview: 0,
	ZoneBusiness: 1,
	ZonePlatform: 2,
	ZoneDemo:     3,
}

func ValidZone(zone string) bool {
	_, ok := zoneRanks[zone]
	return ok
}

func NormalizeZone(zone string) string {
	if zone == "" {
		return ZoneBusiness
	}
	return zone
}

func ZoneRank(zone string) int {
	if rank, ok := zoneRanks[NormalizeZone(zone)]; ok {
		return rank
	}
	return zoneRanks[ZoneBusiness]
}

type Menu struct {
	ID         string              `json:"id"`
	ParentID   string              `json:"parent_id,omitempty"`
	Title      string              `json:"title"`
	TitleKey   string              `json:"title_key,omitempty"`
	Icon       string              `json:"icon,omitempty"`
	LocalIcon  string              `json:"local_icon,omitempty"`
	Order      int                 `json:"order"`
	Zone       string              `json:"zone,omitempty"`
	Type       string              `json:"type"`
	Path       string              `json:"path,omitempty"`
	Component  string              `json:"component,omitempty"`
	Permission string              `json:"permission,omitempty"`
	BindAction string              `json:"bind_action,omitempty"`
	HideInMenu bool                `json:"hide_in_menu,omitempty"`
	KeepAlive  bool                `json:"keep_alive,omitempty"`
	Placement  string              `json:"placement,omitempty"`
	Immersive  bool                `json:"immersive,omitempty"`
	Module     string              `json:"module,omitempty"`
	Surface    auth.Realm          `json:"surface"`
	Navigation *NavigationMetadata `json:"navigation,omitempty"`
}

type Registry struct {
	items    map[string]Menu
	semantic SemanticSearcher
}

func (r *Registry) SetSemanticSearcher(searcher SemanticSearcher) { r.semantic = searcher }

func NewRegistry() *Registry {
	return &Registry{items: make(map[string]Menu)}
}

func (r *Registry) Register(m Menu) error {
	if m.ID == "" {
		return fmt.Errorf("menu id is required")
	}
	if m.Type == "" {
		return fmt.Errorf("menu type is required")
	}
	m.Surface = auth.NormalizeRealm(m.Surface)
	if !m.Surface.Valid() {
		return fmt.Errorf("invalid menu surface: %s", m.Surface)
	}
	switch m.Type {
	case TypeDirectory, TypeMenu, TypeButton:
	default:
		return fmt.Errorf("invalid menu type: %s", m.Type)
	}
	if m.Type == TypeButton && m.Permission == "" && m.BindAction == "" {
		return fmt.Errorf("button menu requires permission or bind_action: %s", m.ID)
	}
	if m.Zone != "" && !ValidZone(m.Zone) {
		return fmt.Errorf("invalid menu zone: %s", m.Zone)
	}
	if m.Icon != "" && !strings.Contains(m.Icon, ":") {
		return fmt.Errorf("menu icon must be collection:name: %s", m.Icon)
	}
	if m.Placement != PlacementDefault && m.Placement != PlacementGlobalAILauncher {
		return fmt.Errorf("invalid menu placement: %s", m.Placement)
	}
	if m.Placement != PlacementDefault && m.Type != TypeMenu {
		return fmt.Errorf("menu placement requires menu type: %s", m.ID)
	}
	if err := validateNavigation(m); err != nil {
		return err
	}
	if _, exists := r.items[m.ID]; exists {
		return fmt.Errorf("menu already registered: %s", m.ID)
	}
	r.items[m.ID] = m
	return nil
}

func validateNavigation(m Menu) error {
	meta := m.Navigation
	if meta == nil {
		return nil
	}
	if meta.Searchable != nil && *meta.Searchable {
		if m.Type != TypeMenu || strings.TrimSpace(m.Path) == "" {
			return fmt.Errorf("searchable navigation requires menu type and path: %s", m.ID)
		}
		if hasPathParameters(m.Path) {
			return fmt.Errorf("searchable navigation path must be stable: %s", m.ID)
		}
	}
	if len([]rune(meta.Description)) > maxNavigationDescriptionLength {
		return fmt.Errorf("navigation description too long: %s", m.ID)
	}
	if len(meta.HelpRef) > maxNavigationHelpRefLength {
		return fmt.Errorf("navigation help_ref too long: %s", m.ID)
	}
	if err := validateNavigationKey(m.ID, meta.DescriptionKey); err != nil {
		return err
	}
	for field, values := range map[string][]string{
		"keywords": meta.Keywords, "keyword_keys": meta.KeywordKeys,
		"use_cases": meta.UseCases, "use_case_keys": meta.UseCaseKeys,
	} {
		if len(values) > maxNavigationTerms {
			return fmt.Errorf("navigation %s has too many values: %s", field, m.ID)
		}
		for _, value := range values {
			if strings.TrimSpace(value) == "" || len([]rune(value)) > maxNavigationTermLength {
				return fmt.Errorf("invalid navigation %s value: %s", field, m.ID)
			}
			if strings.HasSuffix(field, "_keys") {
				if err := validateNavigationKey(m.ID, value); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateNavigationKey(menuID, key string) error {
	if key != "" && !navigationI18nKeyPattern.MatchString(key) {
		return fmt.Errorf("invalid navigation i18n key for %s: %s", menuID, key)
	}
	return nil
}

func hasPathParameters(path string) bool {
	return strings.ContainsAny(path, ":*{}[]")
}

func (r *Registry) List() []Menu {
	out := make([]Menu, 0, len(r.items))
	for _, m := range r.items {
		m.Zone = r.effectiveZone(m)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := ZoneRank(out[i].Zone), ZoneRank(out[j].Zone)
		if ri != rj {
			return ri < rj
		}
		if out[i].Order == out[j].Order {
			return out[i].ID < out[j].ID
		}
		return out[i].Order < out[j].Order
	})
	return out
}

// effectiveZone resolves the nearest declared zone along the parent chain so
// children inherit their group's zone; undeclared roots default to business.
func (r *Registry) effectiveZone(m Menu) string {
	seen := make(map[string]bool)
	cur := m
	for {
		if cur.Zone != "" {
			return cur.Zone
		}
		if cur.ParentID == "" || seen[cur.ID] {
			return ZoneBusiness
		}
		seen[cur.ID] = true
		parent, ok := r.items[cur.ParentID]
		if !ok {
			return ZoneBusiness
		}
		cur = parent
	}
}

// TreeForUser 返回用户可见菜单节点（过滤 button，保留 HideInMenu 以供前端路由注册）。
// HideInMenu 的菜单仍返回给前端用于路由注册，前端通过 hideInMenu meta 控制侧栏隐藏。
func (r *Registry) TreeForUser(realm auth.Realm, hasPerm func(string) bool) []Menu {
	all := r.List()
	visible := make(map[string]Menu, len(all))
	for _, m := range all {
		if m.Surface != auth.NormalizeRealm(realm) {
			continue
		}
		if m.Type == TypeButton {
			continue
		}
		if m.Permission != "" && hasPerm != nil && !hasPerm(m.Permission) {
			continue
		}
		visible[m.ID] = m
	}
	changed := true
	for changed {
		changed = false
		for id, m := range visible {
			if m.Type != TypeDirectory {
				continue
			}
			hasChild := false
			for _, child := range visible {
				if child.ParentID == id {
					hasChild = true
					break
				}
			}
			if !hasChild {
				delete(visible, id)
				changed = true
			}
		}
	}
	out := make([]Menu, 0, len(visible))
	for _, m := range all {
		if _, ok := visible[m.ID]; ok {
			out = append(out, m)
		}
	}
	return out
}

func (r *Registry) ButtonsForUser(realm auth.Realm, hasPerm func(string) bool) []Menu {
	all := r.List()
	out := make([]Menu, 0)
	for _, m := range all {
		if m.Surface != auth.NormalizeRealm(realm) {
			continue
		}
		if m.Type != TypeButton {
			continue
		}
		if m.Permission != "" && hasPerm != nil && !hasPerm(m.Permission) {
			continue
		}
		out = append(out, m)
	}
	return out
}
