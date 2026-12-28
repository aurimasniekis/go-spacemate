package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"testing"
)

// frame is the start of a JPEG of w by h pixels: enough to tell its memory.
func frame(marker byte, w, h int, sampling ...byte) []byte {
	d := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16([]byte{8}, uint16(h)), uint16(w))
	d = append(d, byte(len(sampling)))
	for i, s := range sampling {
		d = append(d, byte(i+1), s, 0)
	}
	return segment(segment([]byte{0xff, 0xd8}, marker, d), 0xda, nil)
}

func TestDecodeMemory(t *testing.T) {
	png := func(interlace byte) []byte {
		return pngChunk([]byte(pngSignature), "IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 16, 6, 0, 0, interlace})
	}
	for name, c := range map[string]struct {
		mediaType string
		content   []byte
		w, h      int
		model     color.Model
		opened    bool
	}{
		// What phones make is opened.
		"12 MP photo":            {"image/jpeg", frame(0xc0, 4000, 3000, 0x22, 0x11, 0x11), 4000, 3000, nil, true},
		"24 MP photo":            {"image/jpeg", frame(0xc0, 5656, 4242, 0x22, 0x11, 0x11), 5656, 4242, nil, true},
		"24 MP, full colour":     {"image/jpeg", frame(0xc0, 5656, 4242, 0x11, 0x11, 0x11), 5656, 4242, nil, true},
		"24 MP progressive":      {"image/jpeg", frame(0xc2, 5656, 4242, 0x22, 0x11, 0x11), 5656, 4242, nil, true},
		"24 MP progressive full": {"image/jpeg", frame(0xc2, 5656, 4242, 0x11, 0x11, 0x11), 5656, 4242, nil, false},
		"four colours":           {"image/jpeg", frame(0xc2, 8000, 5000, 0x11, 0x11, 0x11, 0x11), 8000, 5000, nil, false},
		"40 MP, 8 bits":          {"image/png", nil, 8000, 5000, color.RGBAModel, true},
		"40 MP, 16 bits":         {"image/png", png(0), 8000, 5000, color.RGBA64Model, false},
		"16 bits":                {"image/png", png(0), 6000, 6000, color.RGBA64Model, true},
		"16 bits, interlaced":    {"image/png", png(1), 6000, 6000, color.RGBA64Model, false},
		"lossy WebP":             {"image/webp", []byte("VP8 "), 8000, 5000, nil, true},
		"lossless WebP":          {"image/webp", []byte("VP8L"), 6200, 6200, nil, true},
		"transparent WebP":       {"image/webp", []byte("ALPH"), 8000, 5000, nil, false},
		"GIF":                    {"image/gif", nil, 8000, 5000, nil, true},
	} {
		n := decodeMemory(c.mediaType, c.content, image.Config{ColorModel: c.model, Width: c.w, Height: c.h})
		if n <= maxDecodeMemory != c.opened {
			t.Errorf("%s: %d MB", name, n/mb)
		}
	}
}

// One long row costs far more than its pixels, so a side is limited too.
func TestLongSide(t *testing.T) {
	for name, side := range map[string]uint32{"widest that is read": maxSide, "one more": maxSide + 1} {
		d := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, side), 1)
		c := check(pngChunk([]byte(pngSignature), "IHDR", append(d, 16, 6, 0, 0, 1)))
		if want := map[bool]string{true: ReasonDamaged, false: ReasonPixels}[side <= maxSide]; c.reason != want {
			t.Errorf("%s: %q", name, c.reason)
		}
	}
}

// An image that is too large to open still loses its metadata.
func TestLargeImageIsCleaned(t *testing.T) {
	jpg := bytes.Clone(fixture(t, "camera.jpg"))
	// Every frame in the file, the thumbnail's too, says 20000 wide.
	for at := 0; ; at += 2 {
		i := bytes.Index(jpg[at:], []byte{0xff, 0xc0})
		if i < 0 {
			break
		}
		at += i
		binary.BigEndian.PutUint16(jpg[at+7:], 20000)
	}
	pic := bytes.Clone(fixture(t, "camera.png"))
	binary.BigEndian.PutUint32(pic[16:], 20000)
	binary.BigEndian.PutUint32(pic[29:], crc32.ChecksumIEEE(pic[12:29]))
	webp := bytes.Clone(fixture(t, "camera.webp"))
	canvas := bytes.Index(webp, []byte("VP8X")) + 12
	copy(webp[canvas:], []byte{0x5f, 0x1b, 0, 0x5f, 0x1b, 0}) // 7008 × 7008
	for name, in := range map[string][]byte{"jpeg": jpg, "png": pic, "webp": webp} {
		c := check(in)
		if c.kind != Other || c.reason != ReasonPixels || !c.clean || c.preview != nil {
			t.Errorf("%s: %s %q, clean %v", name, c.kind, c.reason, c.clean)
		}
		if left := traces(c.content); len(left) > 0 {
			t.Errorf("%s: still there: %v", name, left)
		}
		// Without its end the structure is not known to be clean.
		half := c.content[:len(c.content)-20]
		if c := check(half); c.clean || !bytes.Equal(c.content, half) {
			t.Errorf("%s cut off: %q, clean %v", name, c.reason, c.clean)
		}
	}
}

// Only images wait for each other.
func TestTextNeedsNoSlot(t *testing.T) {
	s := New(nil)
	s.decoding <- struct{}{} // an image is being opened
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for name, in := range map[string][]byte{"text": []byte("a log"), "other": {0, 1, 2}} {
		if c, err := s.check(ctx, in); err != nil || c.content == nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.check(ctx, fixture(t, "plain.jpg")); !errors.Is(err, context.Canceled) {
		t.Errorf("an image: %v", err)
	}
}
