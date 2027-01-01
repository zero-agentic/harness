package documents

import (
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestExcel(t *testing.T) {
	data := xlsxFile(t, excelize.Options{}, func(f *excelize.File) {
		percent, err := f.NewStyle(&excelize.Style{NumFmt: 9})
		for _, err := range []error{err,
			f.SetSheetRow("Sheet1", "A1", &[]any{"项目", "two\nlines", "", "last"}),
			f.SetSheetRow("Sheet1", "B4", &[]any{0.25, true}),
			f.SetCellStyle("Sheet1", "B4", "B4", percent),
			f.SetCellValue("Sheet1", "C1000", " "),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.NewSheet("Notes"); err != nil {
			t.Fatal(err)
		}
		if err := f.SetSheetVisible("Notes", false); err != nil {
			t.Fatal(err)
		}
	})
	const want = "--- Sheet: Sheet1 ---\n1\t项目\ttwo lines\t\tlast\n4\t\t25%\tTRUE\n\n--- Hidden sheet: Notes ---\n"
	if got, ok, err := extractor.Text(t.Context(), write(t, "a.xlsx", data)); got != want || !ok || err != nil {
		t.Errorf("%q %v %v", got, ok, err)
	}
}
