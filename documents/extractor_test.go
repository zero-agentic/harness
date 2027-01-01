package documents

import (
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestExtractorTellsTheFiles(t *testing.T) {
	locked := xlsxFile(t, excelize.Options{Password: "secret"}, func(*excelize.File) {})
	old := append([]byte{}, compoundFile...)
	for name, c := range map[string]struct {
		file string
		data []byte
		ok   bool
		err  error
	}{
		"text":                       {"a.txt", []byte("plain"), false, nil},
		"an empty file":              {"a.txt", nil, false, nil},
		"another zip":                {"a.zip", []byte("PK\x03\x04"), false, nil},
		"text about PDF":             {"a.txt", []byte("a file starts with %PDF-"), false, nil},
		"text named pdf":             {"a.pdf", []byte("plain"), false, nil},
		"an old Word file":           {"a.doc", old, true, ErrOldOffice},
		"an old file of another app": {"a.msi", old, false, nil},
		"a locked Excel file":        {"a.xlsx", locked, true, ErrOldOffice},
		"a broken Word file":         {"a.docx", []byte("PK\x03\x04 and no more"), true, ErrBroken},
		"a broken Excel file":        {"a.XLSX", []byte("PK\x03\x04 and no more"), true, ErrBroken},
		"an empty Excel file":        {"a.xlsx", nil, true, ErrBroken},
		"a broken PDF":               {"a.pdf", []byte("%PDF-1.7 and no more"), true, ErrBroken},
	} {
		_, ok, err := extractor.Text(t.Context(), write(t, c.file, c.data))
		if ok != c.ok || !errors.Is(err, c.err) {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
	if _, ok, err := extractor.Text(t.Context(), t.TempDir()); ok || err != nil {
		t.Errorf("a folder: %v %v", ok, err)
	}
	if _, ok, err := extractor.Text(t.Context(), "missing.pdf"); ok || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v %v", ok, err)
	}
}

func TestExtractorStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for name, data := range map[string][]byte{
		"a.docx": docxFile(t, `<w:p><w:t>x</w:t></w:p>`),
		"a.xlsx": xlsxFile(t, excelize.Options{}, func(*excelize.File) {}),
		"a.pdf":  pdfFile("", "BT /F1 12 Tf (x) Tj ET"),
	} {
		if _, ok, err := extractor.Text(ctx, write(t, name, data)); !ok || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
}
