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

// maxPixels is the largest image that is decoded: a file of a few kilobytes can
// unpack to gigabytes.
const maxPixels = 40_000_000

// Reasons why an image is kept as Other.
const (
	ReasonPixels  = "too_many_pixels"
	ReasonDamaged = "damaged" // or uses something the decoder does not know
)

// checked is content as it is stored, with what was found out about it.
type checked struct {
	content, preview []byte
	kind, mediaType  string
	reason           string
	width, height    int
	clean            bool // looked for location data or credentials
	secrets          int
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

// check finds out what content is, from the content alone, and cleans what can
// be cleaned. Whatever is not certainly an image or text stays as it is.
func check(b []byte) checked {
	for _, f := range formats {
		if f.matches(b) {
			c, reason := checkImage(f, b)
			if reason != "" {
				return checked{content: b, kind: Other, mediaType: f.mediaType, reason: reason}
			}
			return c
		}
	}
	if isText(b) {
		clean, n := secret.Remove(b)
		return checked{content: clean, kind: Text, mediaType: "text/plain", clean: true, secrets: n}
	}
	mediaType, _, _ := strings.Cut(http.DetectContentType(b), ";")
	if strings.HasPrefix(mediaType, "text/") {
		mediaType = "application/octet-stream" // in an encoding that is not read here
	}
	return checked{content: b, kind: Other, mediaType: mediaType}
}

func checkImage(f format, b []byte) (c checked, reason string) {
	// The decoders are not ours, and the file is somebody's.
	defer func() {
		if recover() != nil {
			c, reason = checked{}, ReasonDamaged
		}
	}()
	size, err := f.config(b)
	if err != nil || size.Width <= 0 || size.Height <= 0 {
		return c, ReasonDamaged
	}
	if int64(size.Width)*int64(size.Height) > maxPixels {
		return c, ReasonPixels
	}
	c = checked{content: b, kind: Image, mediaType: f.mediaType, width: size.Width, height: size.Height}
	orientation := 1
	if f.strip != nil {
		if c.content, orientation, err = f.strip(b); err != nil {
			return c, ReasonDamaged
		}
		c.clean = true
	}
	// What is stored is what was tried.
	m, err := f.decode(c.content)
	if err != nil {
		return c, ReasonDamaged
	}
	if c.preview, err = preview(m, orientation, len(c.content)); err != nil {
		return c, ReasonDamaged
	}
	if orientation >= 5 {
		c.width, c.height = c.height, c.width
	}
	return c, ""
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
