package export

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
)

type CSV struct{}

func (CSV) Format() string { return "csv" }

func (CSV) Export(ctx context.Context, output io.Writer, rows RowIterator) error {
	if _, err := output.Write([]byte{0xef, 0xbb, 0xbf}); err != nil {
		return err
	}
	w := csv.NewWriter(output)
	columns := rows.Columns()
	headers := make([]string, len(columns))
	for i, column := range columns {
		headers[i] = column.Header
	}
	if err := w.Write(headers); err != nil {
		return err
	}
	for {
		row, ok, err := rows.Next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		values := Values(row, columns)
		cells := make([]string, len(values))
		for i, value := range values {
			if value != nil {
				cells[i] = fmt.Sprint(value)
			}
		}
		if err := w.Write(cells); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
