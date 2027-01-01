package images

import (
	"bytes"
	"image"
	"testing"
)

// TestPhotographsStandUpright: a picture whose left half is red comes out
// with the red where its EXIF orientation puts it.
func TestPhotographsStandUpright(t *testing.T) {
	data := halves(64, 32)
	for o, want := range map[uint16]struct {
		w, h int
		red  image.Point
		blue image.Point
	}{
		1: {64, 32, image.Pt(8, 16), image.Pt(56, 16)},
		2: {64, 32, image.Pt(56, 16), image.Pt(8, 16)},
		3: {64, 32, image.Pt(56, 16), image.Pt(8, 16)},
		4: {64, 32, image.Pt(8, 16), image.Pt(56, 16)},
		5: {32, 64, image.Pt(16, 8), image.Pt(16, 56)},
		6: {32, 64, image.Pt(16, 8), image.Pt(16, 56)},
		7: {32, 64, image.Pt(16, 56), image.Pt(16, 8)},
		8: {32, 64, image.Pt(16, 56), image.Pt(16, 8)},
	} {
		got, ok := Resize(asJPEG(t, data, o), "image/jpeg", ResizeOptions{})
		if !ok || got.Width != want.w || got.Height != want.h {
			t.Errorf("orientation %d: %dx%d %v", o, got.Width, got.Height, ok)
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(got.Data))
		if err != nil {
			t.Fatal(err)
		}
		if r, _, b, _ := img.At(want.red.X, want.red.Y).RGBA(); r < b {
			t.Errorf("orientation %d: no red at %v", o, want.red)
		}
		if r, _, b, _ := img.At(want.blue.X, want.blue.Y).RGBA(); b < r {
			t.Errorf("orientation %d: no blue at %v", o, want.blue)
		}
	}
}

func TestBrokenExifIsUpright(t *testing.T) {
	data := asJPEG(t, halves(8, 8), 6)
	for n := range 60 {
		exifOrientation(data[:n])
	}
	if got := exifOrientation([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II\x2a\x00\xff\xff\xff\xff")); got != 1 {
		t.Errorf("an offset beyond the end: %d", got)
	}
}
