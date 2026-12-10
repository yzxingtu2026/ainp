// Package pagination defines transport-neutral list request and result types.
package pagination

const (
	DefaultPage     = 1
	DefaultPageSize = 20
	MaxPageSize     = 100
)

type Request struct {
	Page     int    `title:"页码" json:"page,omitempty" validate:"omitempty,min=1"`
	PageSize int    `title:"每页数量" json:"page_size,omitempty" validate:"omitempty,min=1,max=100"`
	SortBy   string `title:"排序字段" json:"sort_by,omitempty" validate:"omitempty"`
	SortDir  string `title:"排序方向" json:"sort_dir,omitempty" validate:"omitempty,oneof=asc desc"`
}

func (r *Request) Normalize() {
	if r.Page == 0 {
		r.Page = DefaultPage
	}
	if r.PageSize == 0 {
		r.PageSize = DefaultPageSize
	}
}

func (r Request) Offset() int {
	return (r.Page - 1) * r.PageSize
}

type Result[T any] struct {
	Items    []T   `title:"数据项" json:"items"`
	Total    int64 `title:"总数" json:"total"`
	Page     int   `title:"页码" json:"page"`
	PageSize int   `title:"每页数量" json:"page_size"`
}

func NewResult[T any](items []T, total int64, request Request) Result[T] {
	if items == nil {
		items = []T{}
	}
	return Result[T]{Items: items, Total: total, Page: request.Page, PageSize: request.PageSize}
}
