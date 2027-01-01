package documents

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"strings"
)

// wordText writes the paragraphs of a Word file, and the rows of its tables
// with their cells between bars.
func wordText(_ context.Context, f *os.File, size int64, w *writer) error {
	z, err := zip.NewReader(f, size)
	if err != nil {
		return ErrBroken
	}
	part, err := z.Open("word/document.xml")
	if err != nil {
		return ErrBroken
	}
	defer part.Close()
	limited := &io.LimitedReader{R: part, N: maxUnpackedBytes}
	d := wordDocument{d: xml.NewDecoder(limited), w: w}
	err = d.body()
	switch {
	case limited.N <= 0:
		return ErrTooLarge
	case err == nil || errors.Is(err, errFull) || w.ctx.Err() != nil:
		return err
	}
	return ErrBroken
}

// wordDocument reads the elements of WordprocessingML that hold text.
type wordDocument struct {
	d *xml.Decoder
	w *writer
	// line is the paragraph so far, or in a table the row.
	line strings.Builder
	// tables counts the tables the decoder is in, cells the cells of the row.
	tables, cells int
}

func (d *wordDocument) body() error {
	for {
		t, err := d.d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		switch t := t.(type) {
		case xml.StartElement:
			err = d.start(t)
		case xml.EndElement:
			err = d.end(t.Name.Local)
		}
		if err != nil {
			return err
		}
	}
}

func (d *wordDocument) start(t xml.StartElement) error {
	switch t.Name.Local {
	case "t":
		var text string
		if err := d.d.DecodeElement(&text, &t); err != nil {
			return err
		}
		d.line.WriteString(text)
	case "tab":
		d.line.WriteString("\t")
	case "br", "cr":
		d.newLine()
	case "numPr":
		d.line.WriteString("- ")
	case "tbl":
		d.tables++
	case "tr":
		d.cells = 0
	case "tc":
		if d.cells++; d.cells > 1 {
			d.line.WriteString(" | ")
		}
	case "Fallback", "pPrChange", "tabs":
		// The same drawing again for old versions, a paragraph's settings
		// before a change, and its tab stops.
		return d.d.Skip()
	}
	return nil
}

func (d *wordDocument) end(name string) error {
	switch {
	case name == "tbl":
		d.tables--
	case name == "tr" || name == "p" && d.tables == 0:
		line := strings.TrimRight(d.line.String(), " \t\n")
		d.line.Reset()
		return d.w.add(line + "\n")
	case name == "p":
		d.line.WriteString(" ")
	}
	return nil
}

// newLine breaks a paragraph's line; a table's row stays one.
func (d *wordDocument) newLine() {
	if d.tables > 0 {
		d.line.WriteString(" ")
		return
	}
	d.line.WriteString("\n")
}
