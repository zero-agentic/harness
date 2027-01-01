package documents

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPDF(t *testing.T) {
	path := write(t, "a.pdf", pdfFile("",
		"BT /F1 12 Tf 50 700 Td (First line) Tj 0 -20 Td (second line) Tj ET",
		"0 0 100 100 re f",
		"BT /F2 12 Tf 50 700 Td <00010002> Tj ET"))
	const want = "--- Page 1 of 3 ---\nFirst line\nsecond line\n\n--- Page 3 of 3 ---\n你好\n\n[Pages without text, such as scans or pictures, were left out.]"
	if got, ok, err := extractor.Text(t.Context(), path); got != want || !ok || err != nil {
		t.Errorf("%q %v %v", got, ok, err)
	}
	// The module works for the next file, also after a broken one.
	if _, _, err := extractor.Text(t.Context(), write(t, "b.pdf", []byte("%PDF-1.7"))); !errors.Is(err, ErrBroken) {
		t.Errorf("a broken PDF: %v", err)
	}
	if got, _, err := extractor.Text(t.Context(), write(t, "c.pdf", pdfFile("", "0 0 100 100 re f"))); got != "[The PDF has no text. Its pages are probably scans or pictures.]" || err != nil {
		t.Errorf("a scan: %q %v", got, err)
	}
}

func TestPDFWithAPassword(t *testing.T) {
	key := strings.Repeat("00", 32)
	path := write(t, "a.pdf", pdfFile("/ID [<00> <00>] /Encrypt << /Filter /Standard /V 1 /R 2 /P -4 /O <"+key+"> /U <"+key+"> >>", "BT /F1 12 Tf (x) Tj ET"))
	if _, ok, err := extractor.Text(t.Context(), path); !ok || !errors.Is(err, ErrPassword) {
		t.Errorf("%v %v", ok, err)
	}
}

// TestPDFStopsInTheMiddle: a call that PDFium is in the middle of ends with
// its context, and the next file is read.
func TestPDFStopsInTheMiddle(t *testing.T) {
	small := write(t, "small.pdf", pdfFile("", "BT /F1 12 Tf 50 700 Td (small) Tj ET"))
	if _, _, err := extractor.Text(t.Context(), small); err != nil {
		t.Fatal(err)
	}
	large := write(t, "large.pdf", pdfFile("", "BT /F1 1 Tf 50 700 Td "+strings.Repeat("(abcdefghij) Tj 0 -1 Td ", 400_000)+"ET"))
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, ok, err := extractor.Text(ctx, large); !ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v %v", ok, err)
	}
	t.Logf("stopped after %v", time.Since(began))
	if got, _, err := extractor.Text(t.Context(), small); !strings.Contains(got, "small") || err != nil {
		t.Errorf("the next file: %q %v", got, err)
	}
}
