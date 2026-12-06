// Package export provides bounded row iteration and pluggable file encoders.
package export

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

type ExportColumn struct {
	Header    string
	Field     string
	Formatter func(any) any
}

// RowIterator exposes one row at a time. Implementations should fetch bounded batches.
type RowIterator interface {
	Columns() []ExportColumn
	Next(context.Context) (map[string]any, bool, error)
}

type Exporter interface {
	Format() string
	Export(context.Context, io.Writer, RowIterator) error
}

func ContentType(e Exporter) string {
	switch e.Format() {
	case "csv":
		return "text/csv; charset=utf-8"
	case "xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	if typed, ok := e.(interface{ ContentType() string }); ok {
		return typed.ContentType()
	}
	return "application/octet-stream"
}

type Registry struct {
	mu    sync.RWMutex
	items map[string]Exporter
}

func NewRegistry() *Registry { return &Registry{items: make(map[string]Exporter)} }

func (r *Registry) Register(e Exporter) error {
	if e == nil || strings.TrimSpace(e.Format()) == "" || e.Format() != strings.ToLower(e.Format()) {
		return fmt.Errorf("export: format must be a nonempty lowercase name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[e.Format()]; ok {
		return fmt.Errorf("export: duplicate format %q", e.Format())
	}
	r.items[e.Format()] = e
	return nil
}

func (r *Registry) Get(format string) (Exporter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.items[format]
	return e, ok
}

func (r *Registry) Formats() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.items))
	for format := range r.items {
		out = append(out, format)
	}
	sort.Strings(out)
	return out
}

func Values(row map[string]any, columns []ExportColumn) []any {
	values := make([]any, len(columns))
	for i, column := range columns {
		value := row[column.Field]
		if column.Formatter != nil {
			value = column.Formatter(value)
		}
		values[i] = value
	}
	return values
}

// BatchIterator enforces bounded fetches and advances by an opaque keyset cursor.
type BatchIterator struct {
	Fields    []ExportColumn
	BatchSize int
	Fetch     func(context.Context, string, int) ([]map[string]any, string, error)
	cursor    string
	rows      []map[string]any
	index     int
	done      bool
}

func (i *BatchIterator) Columns() []ExportColumn { return i.Fields }

func (i *BatchIterator) Next(ctx context.Context) (map[string]any, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	for i.index >= len(i.rows) {
		if i.done {
			return nil, false, nil
		}
		limit := i.BatchSize
		if limit < 1 || limit > 1000 {
			limit = 500
		}
		rows, cursor, err := i.Fetch(ctx, i.cursor, limit)
		if err != nil {
			return nil, false, err
		}
		if len(rows) > limit {
			return nil, false, fmt.Errorf("export: fetch exceeded batch size")
		}
		if len(rows) != 0 && cursor == i.cursor {
			return nil, false, fmt.Errorf("export: keyset cursor did not advance")
		}
		i.rows, i.index, i.cursor = rows, 0, cursor
		i.done = len(rows) < limit
		if len(rows) == 0 {
			return nil, false, nil
		}
	}
	row := i.rows[i.index]
	i.index++
	return row, true, nil
}
