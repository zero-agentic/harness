package documents

import (
	"context"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// excelText writes the rows of each sheet that hold something, after their
// numbers, with a tab between the cells.
func excelText(_ context.Context, f *os.File, size int64, w *writer) error {
	book, err := excelize.OpenReader(io.NewSectionReader(f, 0, size), excelize.Options{UnzipSizeLimit: maxUnpackedBytes})
	if err != nil {
		return ErrBroken
	}
	// The rest of a large sheet is in a temporary file until then.
	defer book.Close()
	for _, name := range book.GetSheetList() {
		if err := sheet(book, name, w); err != nil {
			return err
		}
	}
	return nil
}

func sheet(book *excelize.File, name string, w *writer) error {
	kind := "Sheet"
	if visible, err := book.GetSheetVisible(name); err == nil && !visible {
		kind = "Hidden sheet"
	}
	if err := w.heading("%s: %s", kind, name); err != nil {
		return err
	}
	rows, err := book.Rows(name)
	if err != nil {
		// A chart has a sheet without rows.
		return nil
	}
	defer rows.Close()
	for n := 1; rows.Next(); n++ {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		cells, err := rows.Columns()
		if err != nil {
			return ErrBroken
		}
		for i, c := range cells {
			cells[i] = strings.Join(strings.Fields(c), " ")
		}
		line := strings.TrimRight(strings.Join(cells, "\t"), "\t")
		if line == "" {
			continue
		}
		if err := w.add(strconv.Itoa(n) + "\t" + line + "\n"); err != nil {
			return err
		}
	}
	if rows.Error() != nil {
		return ErrBroken
	}
	return nil
}
