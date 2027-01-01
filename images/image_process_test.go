package images

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

func TestProcess(t *testing.T) {
	small, large := asPNG(t, halves(2, 2)), asPNG(t, halves(2250, 30))
	for name, c := range map[string]struct {
		data     []byte
		mimeType string
		o        ProcessOptions
		want     string
		hints    []string
	}{
		"one that fits":          {small, "image/png", ProcessOptions{}, "image/png", nil},
		"parameters of its type": {small, "Image/PNG; charset=binary", ProcessOptions{}, "image/png", nil},
		"a type nobody takes": {bmp1x1(), "image/bmp", ProcessOptions{}, "image/png",
			[]string{"[Image converted from image/bmp to image/png.]"}},
		"one too wide": {large, "image/png", ProcessOptions{}, "image/png",
			[]string{"[Image: original 2250x30, displayed at 2000x27. Multiply coordinates by 1.13 to map to original image.]"}},
		"one to keep": {large, "image/png", ProcessOptions{KeepSize: true}, "image/png", nil},
	} {
		got, err := Process(c.data, c.mimeType, c.o)
		if err != nil || got.MimeType != c.want || !slices.Equal(got.Hints, c.hints) || DetectMimeType(got.Data) != c.want {
			t.Errorf("%s: %s %q %v", name, got.MimeType, got.Hints, err)
		}
		if c.hints == nil && !bytes.Equal(got.Data, c.data) {
			t.Errorf("%s: the picture changed", name)
		}
	}
	if _, err := Process([]byte("nothing"), "image/tiff", ProcessOptions{}); !errors.Is(err, ErrNotConverted) {
		t.Errorf("an unreadable type: %v", err)
	}
	if _, err := Process([]byte("nothing"), "image/png", ProcessOptions{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("an unreadable PNG: %v", err)
	}
}
