package files

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/aurimasniekis/go-spacemate/internal/storetest"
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
	webp := func(names ...string) []byte {
		b := []byte("RIFF....WEBP")
		for _, name := range names {
			b = riffChunk(b, name, []byte{1, 0, 0})
		}
		return b
	}
	// The segment that asks for a conversion may stand anywhere.
	adobe := append(frame(0xc0, 7300, 5400, 0x11, 0x11, 0x11), segment(nil, 0xee, []byte("Adobe\x00\x64\x00\x00\x00\x00\x00"))...)
	jfif := bytes.Clone(adobe)
	jfif = append(segment([]byte{0xff, 0xd8}, 0xe0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")), jfif[2:]...)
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
		"40 MP, 8 bits":          {"image/png", png(0), 8000, 5000, color.RGBAModel, true},
		"40 MP, 16 bits":         {"image/png", png(0), 8000, 5000, color.RGBA64Model, false},
		"16 bits":                {"image/png", png(0), 6000, 6000, color.RGBA64Model, true},
		"16 bits, interlaced":    {"image/png", png(1), 6000, 6000, color.RGBA64Model, false},
		"reduced in one way":     {"image/jpeg", frame(0xc2, 7300, 5400, 0x24, 0x11, 0x11), 7300, 5400, nil, false},
		"converted":              {"image/jpeg", adobe, 7300, 5400, nil, true},
		"JFIF is not converted":  {"image/jpeg", jfif, 7300, 5400, nil, true},
		"lossy WebP":             {"image/webp", webp("VP8X", "VP8 "), 8000, 5000, nil, true},
		"lossless WebP":          {"image/webp", webp("VP8L"), 3100, 3100, nil, true},
		"large lossless WebP":    {"image/webp", webp("VP8L"), 3500, 3500, nil, false},
		"transparent WebP":       {"image/webp", webp("VP8X", "ALPH", "VP8 "), 3500, 3500, nil, false},
		"GIF":                    {"image/gif", nil, 8000, 5000, nil, true},
	} {
		n := decodeMemory(c.mediaType, c.content, image.Config{ColorModel: c.model, Width: c.w, Height: c.h})
		if n <= maxDecodeMemory != c.opened {
			t.Errorf("%s: %d MB", name, n/mb)
		}
	}
}

// The estimate does not depend on where the segment is that asks for a
// conversion, but on whether the decoder does it.
func TestConvertedJPEG(t *testing.T) {
	size := image.Config{Width: 1000, Height: 1000}
	plain := frame(0xc0, 1000, 1000, 0x22, 0x11, 0x11)
	adobe := segment(nil, 0xee, []byte("Adobe\x00\x64\x00\x00\x00\x00\x00"))
	want := decodeMemory("image/jpeg", plain, size) * 11 / 3 // 1.5 and 4 bytes more
	for name, b := range map[string][]byte{"before": slices.Concat(plain[:2], adobe, plain[2:]), "after": slices.Concat(plain, adobe)} {
		if got := decodeMemory("image/jpeg", b, size); got != want {
			t.Errorf("%s the frame: %d, want %d", name, got, want)
		}
	}
}

// What a decoder really takes is not more than was expected. The images here
// have no picture data, but the memory for it is taken before that is noticed.
func TestEstimateHolds(t *testing.T) {
	const side = 700
	sos := func(n int, last byte) []byte { // one scan with all colours
		d := []byte{byte(n)}
		for i := range n {
			d = append(d, byte(i+1), 0)
		}
		return append(segment(nil, 0xda, append(d, 0, last, 0)), 0, 0, 0xff, 0xd9)
	}
	head := func(marker byte, sampling ...byte) []byte {
		b := frame(marker, side, side, sampling...)
		last := byte(63)
		if marker == 0xc2 {
			last = 0 // where a progressive one starts
		}
		return append(b[:len(b)-4], sos(len(sampling), last)...) // with its own scan
	}
	cases := map[string][]byte{
		"photo": head(0xc0, 0x22, 0x11, 0x11), "full colour": head(0xc0, 0x11, 0x11, 0x11), "grey": head(0xc0, 0x22), "four colours": head(0xc0, 0x22, 0x11, 0x11, 0x22),
		"reduced in one way": head(0xc0, 0x24, 0x11, 0x11), "progressive": head(0xc2, 0x22, 0x11, 0x11),
	}
	for _, depth := range []byte{8, 16} {
		for _, colours := range []byte{0, 2, 4, 6} {
			for _, interlace := range []byte{0, 1} {
				d := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, side), side)
				b := pngChunk([]byte(pngSignature), "IHDR", append(d, depth, colours, 0, 0, interlace))
				if colours < 4 {
					b = pngChunk(b, "tRNS", make([]byte, 2+2*colours))
				}
				var data bytes.Buffer
				z := zlib.NewWriter(&data)
				_, _ = z.Write(make([]byte, 9*side*side))
				_ = z.Close()
				cases[fmt.Sprintf("PNG %d %d %d", depth, colours, interlace)] = pngChunk(pngChunk(b, "IDAT", data.Bytes()), "IEND", nil)
			}
		}
	}
	for name, b := range cases {
		f, _ := imageFormat(b)
		size, err := f.config(b)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _ = f.decode(b)
		runtime.ReadMemStats(&after)
		took, expected := int64(after.TotalAlloc-before.TotalAlloc), decodeMemory(f.mediaType, b, size)+mb
		if took > expected || took < side*side {
			t.Errorf("%s: took %d KB, expected %d", name, took>>10, expected>>10)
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

// A text does not wait for an image, nor an image for a text.
func TestSlots(t *testing.T) {
	s := New(storetest.Open(t), t.TempDir())
	for _, c := range []struct {
		taken          chan struct{}
		waits, through []byte
	}{{s.decoding, fixture(t, "plain.jpg"), []byte("a log")}, {s.cleaning, []byte("a log"), fixture(t, "plain.jpg")}} {
		c.taken <- struct{}{}
		if _, err := s.Save(t.Context(), "sarah", "x", -1, bytes.NewReader(c.through)); err != nil {
			t.Errorf("%.5q: %v", c.through, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		if _, err := s.Save(ctx, "sarah", "x", -1, bytes.NewReader(c.waits)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%.5q: %v", c.waits, err)
		}
		cancel()
		<-c.taken
	}
	if !s.reading.TryAcquire(readingBytes) {
		t.Error("room was not given back")
	}
}
