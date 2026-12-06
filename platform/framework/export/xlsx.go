package export

import (
	"context"
	"fmt"
	"io"

	"github.com/xuri/excelize/v2"
)

const XLSXSheetRows = 1048576

type XLSX struct{ SheetRows int } // SheetRows is for bounded test fixtures; zero uses the XLSX limit.

func (XLSX) Format() string { return "xlsx" }

func (x XLSX) Export(ctx context.Context, output io.Writer, rows RowIterator) error {
	book := excelize.NewFile()
	defer book.Close()
	columns := rows.Columns()
	headers := make([]any, len(columns))
	for i, column := range columns {
		headers[i] = column.Header
	}
	index := 0
	var writer *excelize.StreamWriter
	rowNumber := 0
	maxRows := x.SheetRows
	if maxRows <= 0 || maxRows > XLSXSheetRows {
		maxRows = XLSXSheetRows
	}
	openSheet := func() error {
		if writer != nil {
			if err := writer.Flush(); err != nil {
				return err
			}
		}
		index++
		name := fmt.Sprintf("Sheet%d", index)
		if index == 1 {
			if err := book.SetSheetName("Sheet1", name); err != nil {
				return err
			}
		} else if _, err := book.NewSheet(name); err != nil {
			return err
		}
		var err error
		writer, err = book.NewStreamWriter(name)
		if err != nil {
			return err
		}
		rowNumber = 1
		return writer.SetRow("A1", headers)
	}
	if err := openSheet(); err != nil {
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
		if rowNumber == maxRows {
			if err := openSheet(); err != nil {
				return err
			}
		}
		rowNumber++
		cell, err := excelize.CoordinatesToCellName(1, rowNumber)
		if err != nil {
			return err
		}
		if err := writer.SetRow(cell, Values(row, columns)); err != nil {
			return err
		}
	}
	if err := writer.Flush(); err != nil {
		return err
	}
	return book.Write(output)
}
