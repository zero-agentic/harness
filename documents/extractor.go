// Package documents reads the text of documents that are not plain text: PDF,
// Word and Excel files. The files come from anywhere: their sizes are limited,
// and a PDF is parsed in a WebAssembly sandbox that sees no file but it.
package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Types names what Extractor reads, for a tool's description.
const Types = "PDF, Word (docx) and Excel (xlsx) files"

// Errors of Extractor.Text. Their texts are sentences the model reads.
var (
	ErrPassword  = errors.New("The document is protected by a password.")
	ErrOldOffice = errors.New("The document is in the format of Office before 2007, or protected by a password. Save it as docx or xlsx without one to read it.")
	ErrTooLarge  = errors.New("The document is too large to read.")
	ErrBroken    = errors.New("The document is damaged or not what its name says.")
	ErrTooSlow   = errors.New("Reading the document took too long.")
)

// The limits of a document: of the file, of what it unpacks to, of the text it
// gives, and of the time it takes.
const (
	maxFileBytes     = 100 << 20
	maxUnpackedBytes = 400 << 20
	maxTextBytes     = 8 << 20
	maxTime          = time.Minute
)

var (
	wordExtensions  = []string{".docx", ".docm", ".dotx", ".dotm"}
	excelExtensions = []string{".xlsx", ".xlsm", ".xltx", ".xltm"}
	oldExtensions   = []string{".doc", ".dot", ".xls", ".xlt"}
)

// compoundFile starts Office files before 2007, and later ones with a password.
var compoundFile = []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}

// Extractor reads documents. Its methods may be called from any goroutine.
type Extractor struct{ pdf pdfReader }

// NewExtractor is an Extractor; it loads what PDF files need with the first.
func NewExtractor() *Extractor { return &Extractor{} }

// Close frees what reading PDF files took.
func (e *Extractor) Close() error { return e.pdf.close() }

// Text is the text of the document at path, with a line that names each page
// or sheet; false when the file is none of Types.
func (e *Extractor) Text(ctx context.Context, path string) (text string, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false, err
	}
	head := make([]byte, 1024)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", false, err
	}
	head = head[:n]
	extract := e.reader(strings.ToLower(filepath.Ext(path)), head)
	if extract == nil {
		return "", false, nil
	}
	if info.Size() > maxFileBytes {
		return "", true, ErrTooLarge
	}
	ctx, cancel := context.WithTimeoutCause(ctx, maxTime, ErrTooSlow)
	defer cancel()
	// A document made to break its parser ends its reading, not the app.
	defer func() {
		if recover() != nil {
			text, err = "", ErrBroken
		}
	}()
	w := &writer{ctx: ctx}
	err = extract(ctx, f, info.Size(), w)
	switch {
	case ctx.Err() != nil:
		return "", true, context.Cause(ctx)
	case errors.Is(err, errFull):
		return w.String() + "\n[The rest of the document was left out.]", true, nil
	case err != nil:
		return "", true, err
	}
	return w.String(), true, nil
}

// reader is what reads a file of the extension that starts with head, nil for
// none.
func (e *Extractor) reader(extension string, head []byte) func(context.Context, *os.File, int64, *writer) error {
	word, excel := slices.Contains(wordExtensions, extension), slices.Contains(excelExtensions, extension)
	switch {
	case bytes.Contains(head, []byte("%PDF-")) && (extension == ".pdf" || bytes.HasPrefix(head, []byte("%PDF-"))):
		return e.pdf.text
	case bytes.HasPrefix(head, compoundFile) && (word || excel || slices.Contains(oldExtensions, extension)):
		return func(context.Context, *os.File, int64, *writer) error { return ErrOldOffice }
	case word:
		return wordText
	case excel:
		return excelText
	}
	return nil
}

// errFull ends a document whose text is as long as it may be.
var errFull = errors.New("documents: the text is full")

// writer takes a document's text, until it is full or its context is done.
type writer struct {
	strings.Builder
	ctx context.Context
}

func (w *writer) add(text string) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if w.Len()+len(text) > maxTextBytes {
		return errFull
	}
	w.WriteString(text)
	return nil
}

// heading starts a part of the document: a page or a sheet.
func (w *writer) heading(format string, args ...any) error {
	before := ""
	if w.Len() > 0 {
		before = "\n"
	}
	return w.add(before + "--- " + fmt.Sprintf(format, args...) + " ---\n")
}
