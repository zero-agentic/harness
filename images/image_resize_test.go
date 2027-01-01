package images

import (
	"bytes"
	"image"
	"testing"
)

func TestResizeFitsThePixels(t *testing.T) {
	for _, c := range []struct{ w, h, wantW, wantH int }{{400, 100, 200, 50}, {100, 400, 25, 100}, {300, 300, 100, 100}, {4000, 1, 200, 1}} {
		got, ok := Resize(asPNG(t, halves(c.w, c.h)), "image/png", ResizeOptions{MaxWidth: 200, MaxHeight: 100})
		if !ok || got.Width != c.wantW || got.Height != c.wantH || !got.WasResized || got.OriginalWidth != c.w || got.OriginalHeight != c.h {
			t.Errorf("%dx%d: %dx%d %v", c.w, c.h, got.Width, got.Height, ok)
		}
		size, _, err := image.DecodeConfig(bytes.NewReader(got.Data))
		if err != nil || size.Width != c.wantW || size.Height != c.wantH {
			t.Errorf("%dx%d encoded as %dx%d: %v", c.w, c.h, size.Width, size.Height, err)
		}
	}
}

func TestResizeFitsTheBytes(t *testing.T) {
	data := asPNG(t, noise(200, 200))
	got, ok := Resize(data, "image/png", ResizeOptions{MaxBytes: 30_000})
	if !ok || got.MimeType != "image/jpeg" || got.Width != 200 || got.WasResized || base64Len(len(got.Data)) >= 30_000 {
		t.Errorf("lower quality: %s %dx%d, %d bytes, %v", got.MimeType, got.Width, got.Height, len(got.Data), ok)
	}
	got, ok = Resize(data, "image/png", ResizeOptions{MaxBytes: 3000})
	if !ok || got.Width >= 200 || !got.WasResized || base64Len(len(got.Data)) >= 3000 {
		t.Errorf("smaller: %dx%d, %d bytes, %v", got.Width, got.Height, len(got.Data), ok)
	}
	if _, ok := Resize(data, "image/png", ResizeOptions{MaxBytes: 10}); ok {
		t.Error("nothing fits 10 bytes")
	}
}
