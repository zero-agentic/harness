package documents

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"unicode"

	"github.com/klippa-app/go-pdfium"
	pdfiumerrors "github.com/klippa-app/go-pdfium/errors"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
)

const (
	// maxPDFReaders are how many PDF files are read at once.
	maxPDFReaders = 2
	// maxPDFMemory is a reader's memory in pages of 64 KB: 1 GB.
	maxPDFMemory = 1 << 14
)

// pdfReader reads PDF files with PDFium, compiled to WebAssembly. It compiles
// the module for the first one, which takes about a second.
type pdfReader struct {
	mu   sync.Mutex
	pool pdfium.Pool
}

func (r *pdfReader) text(ctx context.Context, f *os.File, size int64, w *writer) error {
	data := make([]byte, size)
	if _, err := f.ReadAt(data, 0); err != nil && err != io.EOF {
		return err
	}
	pool, err := r.open(ctx)
	if err != nil {
		return err
	}
	instance, err := pool.GetInstanceWithContext(ctx)
	if err != nil {
		return err
	}
	// The instance's calls take no context: killing it ends the one that runs.
	killed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		instance.Kill()
		close(killed)
	})
	defer func() {
		if stop() {
			instance.Close()
		} else {
			<-killed
		}
	}()
	doc, err := instance.OpenDocument(&requests.OpenDocument{File: &data})
	if errors.Is(err, pdfiumerrors.ErrPassword) {
		return ErrPassword
	}
	if err != nil {
		return ErrBroken
	}
	count, err := instance.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return ErrBroken
	}
	return pages(instance, doc.Document, count.PageCount, w)
}

// open is the pool of the module, which outlives the call that made it.
func (r *pdfReader) open(ctx context.Context) (pdfium.Pool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pool != nil {
		return r.pool, nil
	}
	pool, err := webassembly.Init(webassembly.Config{
		Context:  context.WithoutCancel(ctx),
		MaxTotal: maxPDFReaders,
		// No folder of the computer, which is the default.
		FSConfig: wazero.NewFSConfig(),
		// The features are those the module needs.
		RuntimeConfig: wazero.NewRuntimeConfig().
			WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling).
			WithMemoryLimitPages(maxPDFMemory).
			WithCloseOnContextDone(true),
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if err != nil {
		return nil, err
	}
	r.pool = pool
	return pool, nil
}

func (r *pdfReader) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pool == nil {
		return nil
	}
	pool := r.pool
	r.pool = nil
	return pool.Close()
}

// pages writes the text of each page. A page that cannot be read is said to
// be so.
func pages(instance pdfium.Pdfium, doc references.FPDF_DOCUMENT, count int, w *writer) error {
	empty := 0
	for i := range count {
		page, err := instance.GetPageText(&requests.GetPageText{Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc, Index: i}}})
		if w.ctx.Err() != nil {
			return w.ctx.Err()
		}
		text := "[This page could not be read.]"
		if err == nil {
			text = pageText(page.Text)
		}
		if text == "" {
			empty++
			continue
		}
		if err := w.heading("Page %d of %d", i+1, count); err != nil {
			return err
		}
		if err := w.add(text + "\n"); err != nil {
			return err
		}
	}
	switch {
	case empty == count:
		return w.add("[The PDF has no text. Its pages are probably scans or pictures.]")
	case empty > 0:
		return w.add("\n[Pages without text, such as scans or pictures, were left out.]")
	}
	return nil
}

// pageText is a page's text with plain line ends, and without the characters
// PDFium marks hyphens and unknown letters with.
func pageText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r == 0xfffe || r == 0xffff || unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}
