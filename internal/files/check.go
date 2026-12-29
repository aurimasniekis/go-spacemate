package files

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/webp"

	"github.com/aurimasniekis/go-spacemate/internal/secret"
)

// What is decoded is limited, because a file of a few kilobytes can unpack to
// gigabytes. An image beyond a limit is kept, but only as a download.
const (
	maxPixels = 40_000_000
	// maxSide: decoders keep whole rows besides the image, so one very long
	// row costs far more than its pixels.
	maxSide = 16384
)

// Reasons why an image is kept as Other.
const (
	ReasonPixels  = "too_many_pixels" // or too large to open for another cause
	ReasonDamaged = "damaged"         // or uses something the decoder does not know
)

// checked is content as it is stored, with what was found out about it.
type checked struct {
	content, preview []byte
	kind, mediaType  string
	reason           string
	width, height    int
	clean            bool // looked for location data or credentials
	secrets          int
	memory           int64 // that opening it may have taken
}

type format struct {
	mediaType, magic string
	config           func([]byte) (image.Config, error)
	decode           func([]byte) (image.Image, error)
	strip            func([]byte) ([]byte, int, error) // nil: the metadata stays
}

//nolint:gochecknoglobals // read-only
var formats = []format{
	{"image/png", pngSignature, func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) },
		func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }, stripPNG},
	{"image/jpeg", "\xff\xd8\xff", func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) },
		func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }, stripJPEG},
	{"image/webp", "RIFF????WEBP", func(b []byte) (image.Config, error) { return webp.DecodeConfig(bytes.NewReader(b)) },
		func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) }, stripWebP},
	{"image/gif", "GIF8?a", func(b []byte) (image.Config, error) { return gif.DecodeConfig(bytes.NewReader(b)) },
		func(b []byte) (image.Image, error) { return gif.Decode(bytes.NewReader(b)) }, nil}, // its first frame
}

func (f format) matches(b []byte) bool {
	if len(b) < len(f.magic) {
		return false
	}
	for i := range len(f.magic) {
		if f.magic[i] != '?' && f.magic[i] != b[i] {
			return false
		}
	}
	return true
}

// imageFormat finds the image format content claims to be in.
func imageFormat(b []byte) (format, bool) {
	for _, f := range formats {
		if f.matches(b) {
			return f, true
		}
	}
	return format{}, false
}

// check finds out what content is, from the content alone, and cleans what can
// be cleaned. Whatever is not certainly an image or text stays as it is. A text
// is cleaned within b, which must not be used afterwards.
func check(b []byte) checked {
	if f, ok := imageFormat(b); ok {
		return checkImage(f, b)
	}
	if isText(b) {
		clean, n, sure := secret.Remove(b)
		return checked{content: clean, kind: Text, mediaType: "text/plain", clean: sure, secrets: n}
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if strings.HasPrefix(mediaType, "text/") {
		mediaType = "application/octet-stream" // in an encoding that is not read here
	}
	return checked{content: b, kind: Other, mediaType: mediaType}
}

func checkImage(f format, b []byte) (c checked) {
	kept := checked{content: b, kind: Other, mediaType: f.mediaType, reason: ReasonDamaged}
	// The decoders are not ours, and the file is somebody's.
	defer func() {
		if recover() != nil {
			c = kept
		}
	}()
	size, err := f.config(b)
	if err != nil || size.Width <= 0 || size.Height <= 0 {
		return kept
	}
	if tooLong(size) {
		kept.reason = ReasonPixels
	}
	content, orientation, clean := b, 1, false
	if f.strip != nil {
		// Without a structure that is in order it is not opened: nobody can
		// say what a decoder would make of it.
		if content, orientation, err = f.strip(b); err != nil {
			return kept
		}
		clean = true
		if size, err = f.config(content); err != nil {
			return kept
		}
	}
	memory := decodeMemory(f.mediaType, content, size) + 2*int64(len(b))
	if tooLong(size) || memory > maxDecodeMemory {
		// Cutting out metadata needs no decoding, so it is done all the same.
		return checked{content: content, kind: Other, mediaType: f.mediaType, reason: ReasonPixels, clean: clean}
	}
	kept.memory = memory + previewMemory
	// What is stored is what was tried.
	m, err := f.decode(content)
	if err != nil {
		return kept
	}
	c = checked{content: content, kind: Image, mediaType: f.mediaType, width: size.Width, height: size.Height, clean: clean, memory: kept.memory}
	if c.preview, err = preview(m, orientation, len(content)); err != nil {
		return kept
	}
	if orientation >= 5 {
		c.width, c.height = c.height, c.width
	}
	return c
}

func tooLong(size image.Config) bool {
	return int64(size.Width)*int64(size.Height) > maxPixels || max(size.Width, size.Height) > maxSide
}

// isText reports whether b is UTF-8 without the control characters that only
// programs use. HTML and SVG are text here, and nothing else.
func isText(b []byte) bool {
	// These may consist of nothing but readable characters.
	if bytes.HasPrefix(b, []byte("%PDF-")) || bytes.HasPrefix(b, []byte("%!PS-")) {
		return false
	}
	if !utf8.Valid(b) {
		return false
	}
	for _, c := range b {
		if c < ' ' && (c < '\b' || c > '\r') && c != 0x1b || c == 0x7f {
			return false
		}
	}
	return true
}

const maxName = 200

// cleanName makes a name safe to show and to give to a browser: no path, no
// control characters, and none that turn the direction of writing, which make
// a program look like a picture.
func cleanName(name string) string {
	name = path.Base(strings.ReplaceAll(strings.ToValidUTF8(name, ""), "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if strings.Trim(name, "./") == "" {
		return "file"
	}
	if r := []rune(name); len(r) > maxName {
		ext := []rune(path.Ext(name))
		if len(ext) > 20 {
			ext = nil
		}
		name = string(r[:maxName-len(ext)]) + string(ext)
	}
	return name
}
