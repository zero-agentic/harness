package documents

import (
	"errors"
	"strings"
	"testing"
)

func TestWord(t *testing.T) {
	path := write(t, "a.docx", docxFile(t, `<w:p><w:pPr><w:tabs><w:tab w:val="left"/></w:tabs></w:pPr><w:r><w:t>合同 </w:t></w:r><w:r><w:t>A &amp; B</w:t></w:r></w:p>`+
		`<w:p><w:pPr><w:numPr/></w:pPr><w:r><w:t>one</w:t><w:tab/><w:t>two</w:t><w:br/><w:t>three</w:t></w:r></w:p>`+
		`<w:p><w:r><w:delText>gone</w:delText></w:r><mc:AlternateContent><mc:Choice><w:t>box</w:t></mc:Choice><mc:Fallback><w:t>box</w:t></mc:Fallback></mc:AlternateContent></w:p>`+
		`<w:tbl><w:tr><w:tc><w:p><w:t>Name</w:t></w:p><w:p><w:t>First</w:t></w:p></w:tc><w:tc><w:p><w:t>Sum</w:t></w:p></w:tc></w:tr>`+
		`<w:tr><w:tc><w:p/></w:tc><w:tc><w:p><w:t>3</w:t></w:p></w:tc></w:tr></w:tbl><w:p><w:t>end</w:t></w:p>`))
	const want = "合同 A & B\n- one\ttwo\nthree\nbox\nName First  | Sum\n  | 3\nend\n"
	if got, ok, err := extractor.Text(t.Context(), path); got != want || !ok || err != nil {
		t.Errorf("%q %v %v", got, ok, err)
	}
	if _, _, err := extractor.Text(t.Context(), write(t, "b.docx", docxFile(t, `<w:p><w:t>x</w:p>`))); !errors.Is(err, ErrBroken) {
		t.Errorf("broken markup: %v", err)
	}
}

func TestLongTextIsCut(t *testing.T) {
	line := strings.Repeat("x", 1<<20)
	path := write(t, "a.docx", docxFile(t, strings.Repeat("<w:p><w:t>"+line+"</w:t></w:p>", 9)))
	got, ok, err := extractor.Text(t.Context(), path)
	if !ok || err != nil || len(got) > maxTextBytes+100 || !strings.HasSuffix(got, "x\n\n[The rest of the document was left out.]") {
		t.Errorf("%d bytes, %v %v", len(got), ok, err)
	}
}
