package pagination

import (
	"strings"

	"github.com/yzxingtu2026/ainp/platform/framework/errs"
	"gorm.io/gorm"
)

// SortWhitelist maps public field names to trusted, constant SQL expressions.
// Values must be supplied by the application, never copied from a request.
type SortWhitelist map[string]string

// ValidateSort rejects fields that a list endpoint has not explicitly exposed.
func ValidateSort(req Request, allowed SortWhitelist) error {
	if req.SortDir != "" && req.SortDir != "asc" && req.SortDir != "desc" {
		return errs.ValidationKey("common.validation_failed", "invalid sort_dir")
	}
	if req.SortBy == "" {
		return nil
	}
	if _, ok := allowed[req.SortBy]; !ok || allowed[req.SortBy] == "" {
		return errs.ValidationKey("common.validation_failed", "invalid sort_by")
	}
	return nil
}

// OrderClause is for tenant-guarded raw queries. A stable unique key is always
// appended when sorting is active. Without a sort, the caller's default order
// is retained so existing list behavior does not change.
func OrderClause(req Request, allowed SortWhitelist, defaultOrder, stableKey string) (string, error) {
	if err := ValidateSort(req, allowed); err != nil {
		return "", err
	}
	if req.SortBy == "" {
		return defaultOrder, nil
	}
	direction := req.SortDir
	if direction == "" {
		direction = "asc"
	}
	return allowed[req.SortBy] + " " + strings.ToUpper(direction) + ", " + stableKey + " ASC", nil
}

// ApplySort applies the same order to a GORM query. Use OrderClause for raw
// tenant queries, which cannot accept a GORM scope.
func ApplySort(req Request, allowed SortWhitelist, defaultOrder, stableKey string) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		order, err := OrderClause(req, allowed, defaultOrder, stableKey)
		if err != nil {
			db.AddError(err)
			return db
		}
		return db.Order(order)
	}
}
