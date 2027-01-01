package images

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"slices"

	"golang.org/x/image/draw"
)

// ResizeOptions are the limits a picture is fitted to; zero is the
// default (DefaultResizeOptions).
type ResizeOptions struct {
	MaxWidth  int
	MaxHeight int
	// MaxBytes limits the base64 of the encoded picture.
	MaxBytes    int
	JpegQuality int
}

// DefaultResizeOptions are 2000 by 2000 pixels, 4.5 MB of base64
// (below Anthropic's 5 MB) and JPEG quality 80.
var DefaultResizeOptions = ResizeOptions{MaxWidth: 2000, MaxHeight: 2000, MaxBytes: 4.5 * 1024 * 1024, JpegQuality: 80}

// withDefaults is o with DefaultResizeOptions for its zero fields.
func (o ResizeOptions) withDefaults() ResizeOptions {
	d := DefaultResizeOptions
	if o.MaxWidth != 0 {
		d.MaxWidth = o.MaxWidth
	}
	if o.MaxHeight != 0 {
		d.MaxHeight = o.MaxHeight
	}
	if o.MaxBytes != 0 {
		d.MaxBytes = o.MaxBytes
	}
	if o.JpegQuality != 0 {
		d.JpegQuality = o.JpegQuality
	}
	return d
}

// Resized is a picture fitted to ResizeOptions.
type Resized struct {
	Data           []byte
	MimeType       string
	OriginalWidth  int
	OriginalHeight int
	Width          int
	Height         int
	WasResized     bool
}

// Resize fits a picture within o: within the pixels, then under MaxBytes, as
// PNG or JPEG, whichever is smaller, then at lower JPEG quality, then at three
// quarters of the size each time down to a pixel. A picture that fits and
// stands upright stays as it is. False when it cannot be read or nothing fits.
func Resize(data []byte, mimeType string, o ResizeOptions) (Resized, bool) {
	o = o.withDefaults()
	img, turned, ok := decode(data)
	if !ok {
		return Resized{}, false
	}
	w0, h0 := img.Bounds().Dx(), img.Bounds().Dy()
	if !turned && w0 <= o.MaxWidth && h0 <= o.MaxHeight && base64Len(len(data)) < o.MaxBytes {
		return Resized{Data: data, MimeType: mimeType, OriginalWidth: w0, OriginalHeight: h0, Width: w0, Height: h0}, true
	}
	w, h := w0, h0
	if w > o.MaxWidth {
		h, w = max(1, (h*o.MaxWidth+w/2)/w), o.MaxWidth
	}
	if h > o.MaxHeight {
		w, h = max(1, (w*o.MaxHeight+h/2)/h), o.MaxHeight
	}
	for {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
		if b, mime, ok := encodeUnder(dst, o); ok {
			return Resized{Data: b, MimeType: mime, OriginalWidth: w0, OriginalHeight: h0, Width: w, Height: h, WasResized: w != w0 || h != h0}, true
		}
		if w == 1 && h == 1 {
			return Resized{}, false
		}
		w, h = max(1, w*3/4), max(1, h*3/4)
	}
}

// encodeUnder is img as PNG or JPEG under o.MaxBytes: the smaller of the two,
// else a JPEG of lower quality.
func encodeUnder(img image.Image, o ResizeOptions) ([]byte, string, bool) {
	fits := func(b []byte) bool { return base64Len(len(b)) < o.MaxBytes }
	var asPNG bytes.Buffer
	if png.Encode(&asPNG, img) != nil {
		return nil, "", false
	}
	for i, q := range slices.Compact([]int{o.JpegQuality, 85, 70, 55, 40}) {
		var asJPEG bytes.Buffer
		if jpeg.Encode(&asJPEG, img, &jpeg.Options{Quality: q}) != nil {
			return nil, "", false
		}
		if i == 0 && asPNG.Len() <= asJPEG.Len() && fits(asPNG.Bytes()) {
			return asPNG.Bytes(), "image/png", true
		}
		if fits(asJPEG.Bytes()) {
			return asJPEG.Bytes(), "image/jpeg", true
		}
	}
	return nil, "", false
}

// base64Len is the length of n bytes in base64.
func base64Len(n int) int { return base64.StdEncoding.EncodedLen(n) }
