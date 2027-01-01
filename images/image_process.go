// Package images readies pictures for a model: it tells their type, turns
// what the model APIs do not take into PNG, sets photographs upright and fits
// them to the APIs' limits.
package images

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// Errors of Process. Their texts are sentences the model reads.
var (
	ErrNotConverted = errors.New("[Image omitted: could not be converted to a supported inline image format.]")
	ErrTooLarge     = errors.New("[Image omitted: could not be resized below the inline image size limit.]")
)

// Processed is a picture ready to send.
type Processed struct {
	Data     []byte
	MimeType string
	// Hints tell the model what was changed.
	Hints []string
}

// ProcessOptions are how Process readies a picture.
type ProcessOptions struct {
	// KeepSize leaves the picture's size as it is.
	KeepSize bool
	Resize   ResizeOptions
}

// Process readies a picture of mimeType to send: as PNG when its type is not
// one the model APIs take, and within o.Resize unless o.KeepSize is set.
func Process(data []byte, mimeType string, o ProcessOptions) (Processed, error) {
	sent, convertedFrom := sentMimeType(mimeType), ""
	if sent == "" {
		png, ok := ConvertToPNG(data)
		if !ok {
			return Processed{}, ErrNotConverted
		}
		data, sent, convertedFrom = png, "image/png", baseMimeType(mimeType)
	}
	p := Processed{Data: data, MimeType: sent}
	if o.KeepSize {
		p.hint(conversionHint(convertedFrom, sent))
		return p, nil
	}
	r, ok := Resize(data, sent, o.Resize)
	if !ok {
		return Processed{}, ErrTooLarge
	}
	p.Data, p.MimeType = r.Data, r.MimeType
	p.hint(conversionHint(convertedFrom, r.MimeType))
	p.hint(formatDimensionNote(r))
	return p, nil
}

func (p *Processed) hint(text string) {
	if text != "" {
		p.Hints = append(p.Hints, text)
	}
}

// baseMimeType is a type without its parameters.
func baseMimeType(mimeType string) string {
	base, _, _ := strings.Cut(mimeType, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

// sentMimeType is mimeType when the model APIs take it, empty else.
func sentMimeType(mimeType string) string {
	switch m := baseMimeType(mimeType); m {
	case "image/png", "image/gif", "image/webp":
		return m
	case "image/jpeg", "image/jpg":
		return "image/jpeg"
	}
	return ""
}

// conversionHint tells the model that a picture's type changed.
func conversionHint(from, to string) string {
	if from == "" || from == to {
		return ""
	}
	return "[Image converted from " + from + " to " + to + ".]"
}

// formatDimensionNote tells the model how a resized picture's coordinates
// map to the original's.
func formatDimensionNote(r Resized) string {
	if !r.WasResized {
		return ""
	}
	scale := float64(r.OriginalWidth) / float64(r.Width)
	return "[Image: original " + strconv.Itoa(r.OriginalWidth) + "x" + strconv.Itoa(r.OriginalHeight) +
		", displayed at " + strconv.Itoa(r.Width) + "x" + strconv.Itoa(r.Height) +
		". Multiply coordinates by " + strconv.FormatFloat(math.Floor(scale*100+0.5)/100, 'f', 2, 64) + " to map to original image.]"
}
