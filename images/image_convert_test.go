package images

import "testing"

func TestConvertToPNG(t *testing.T) {
	got, ok := ConvertToPNG(bmp1x1())
	if !ok || DetectMimeType(got) != "image/png" {
		t.Errorf("a BMP: %v", ok)
	}
	if _, ok := ConvertToPNG([]byte("text")); ok {
		t.Error("text became a picture")
	}
}

// TestPicturesThatClaimTooMuch: a small file that claims a size that would
// fill the memory is not decoded.
func TestPicturesThatClaimTooMuch(t *testing.T) {
	for _, size := range [][2]uint32{{100_000, 100_000}, {1 << 31, 1}, {maxPixels + 1, 1}} {
		if _, ok := ConvertToPNG(bomb(size[0], size[1])); ok {
			t.Errorf("%v was decoded", size)
		}
	}
}
