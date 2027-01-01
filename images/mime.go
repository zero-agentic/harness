package images

import (
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"slices"
	"syscall"
)

// sniffBytes are how many leading bytes tell a picture's type.
const sniffBytes = 4100

var pngSignature = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}

// DetectMimeType is the type of the picture b starts, when it is one Process
// takes: JPEG, PNG (not animated), GIF, WebP or BMP. Empty for anything else.
func DetectMimeType(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		if len(b) > 3 && b[3] == 0xf7 {
			return ""
		}
		return "image/jpeg"
	case bytes.HasPrefix(b, pngSignature):
		if isPng(b) && !isAnimatedPng(b) {
			return "image/png"
		}
		return ""
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case bytes.HasPrefix(b, []byte("RIFF")) && len(b) >= 12 && string(b[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(b, []byte("BM")) && isBmp(b):
		return "image/bmp"
	}
	return ""
}

// DetectFileMimeType is DetectMimeType of the file's first bytes.
func DetectFileMimeType(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Windows reads a folder as "Incorrect function."
	if info, err := f.Stat(); err == nil && info.IsDir() {
		return "", &fs.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
	}
	head := make([]byte, sniffBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	return DetectMimeType(head[:n]), nil
}

func isPng(b []byte) bool {
	return len(b) >= 16 && binary.BigEndian.Uint32(b[8:]) == 13 && string(b[12:16]) == "IHDR"
}

func isAnimatedPng(b []byte) bool {
	offset := len(pngSignature)
	for offset+8 <= len(b) {
		switch string(b[offset+4 : offset+8]) {
		case "acTL":
			return true
		case "IDAT":
			return false
		}
		next := offset + 8 + int(binary.BigEndian.Uint32(b[offset:])) + 4
		if next <= offset || next > len(b) {
			return false
		}
		offset = next
	}
	return false
}

func isBmp(b []byte) bool {
	if len(b) < 26 {
		return false
	}
	le32 := func(at int) uint32 { return binary.LittleEndian.Uint32(b[at:]) }
	le16 := func(at int) uint16 { return binary.LittleEndian.Uint16(b[at:]) }
	declaredFileSize, pixelDataOffset, dibHeaderSize := le32(2), le32(10), le32(14)
	if declaredFileSize != 0 && declaredFileSize < 26 ||
		uint64(pixelDataOffset) < 14+uint64(dibHeaderSize) ||
		declaredFileSize != 0 && pixelDataOffset >= declaredFileSize {
		return false
	}
	var planes, bitsPerPixel uint16
	switch {
	case dibHeaderSize == 12:
		planes, bitsPerPixel = le16(22), le16(24)
	case dibHeaderSize >= 40 && dibHeaderSize <= 124:
		if len(b) < 30 {
			return false
		}
		planes, bitsPerPixel = le16(26), le16(28)
	default:
		return false
	}
	return planes == 1 && slices.Contains([]uint16{1, 4, 8, 16, 24, 32}, bitsPerPixel)
}
