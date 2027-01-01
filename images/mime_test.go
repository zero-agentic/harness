package images

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestDetectMimeType(t *testing.T) {
	animated := append(append([]byte{}, asPNG(t, halves(2, 2))[:33]...), "\x00\x00\x00\x08acTL"...)
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"png":          {asPNG(t, halves(2, 2)), "image/png"},
		"jpeg":         {asJPEG(t, halves(2, 2), 1), "image/jpeg"},
		"gif":          {[]byte("GIF89a"), "image/gif"},
		"webp":         {[]byte("RIFF\x00\x00\x00\x00WEBP"), "image/webp"},
		"bmp":          {bmp1x1(), "image/bmp"},
		"animated png": {animated, ""},
		"jpeg-ls":      {[]byte{0xff, 0xd8, 0xff, 0xf7}, ""},
		"text":         {[]byte("BM is how this text starts, and goes on"), ""},
		"empty":        {nil, ""},
	} {
		if got := DetectMimeType(c.data); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestDetectFileMimeType(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "picture.txt")
	if err := os.WriteFile(path, asPNG(t, halves(2, 2)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := DetectFileMimeType(path); got != "image/png" || err != nil {
		t.Errorf("a PNG: %q %v", got, err)
	}
	if _, err := DetectFileMimeType(dir); !errors.Is(err, syscall.EISDIR) {
		t.Errorf("a folder: %v", err)
	}
}
