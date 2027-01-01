package images

import (
	"bytes"
	"image"
	"image/png"

	// The formats Process reads.
	_ "image/gif"
	_ "image/jpeg"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// maxPixels is the largest picture decoded: a small file can claim a size that
// fills the memory.
const maxPixels = 100_000_000

// ConvertToPNG is the picture data as PNG, upright; false when it cannot be
// read.
func ConvertToPNG(data []byte) ([]byte, bool) {
	img, _, ok := decode(data)
	if !ok {
		return nil, false
	}
	var b bytes.Buffer
	if png.Encode(&b, img) != nil {
		return nil, false
	}
	return b.Bytes(), true
}

// decode is the picture data, upright; turned says that its EXIF orientation
// had it stored another way.
func decode(data []byte) (img image.Image, turned, ok bool) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > maxPixels/c.Height {
		return nil, false, false
	}
	img, _, err = image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false, false
	}
	if o := exifOrientation(data); o > 1 {
		return orient(img, o), true, true
	}
	return img, false, true
}
