package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// traces are what the pictures in testdata say about where and with what they
// were taken: the camera, the seconds of the position in both byte orders, and
// the position in XMP.
func traces(b []byte) (found []string) {
	seconds := binary.LittleEndian.AppendUint32(nil, 1234567)
	other := binary.BigEndian.AppendUint32(nil, 1234567)
	for name, p := range map[string][]byte{"camera": []byte("TestCam"), "position": seconds, "position (big endian)": other, "XMP": []byte("GPSLatitude")} {
		if bytes.Contains(b, p) {
			found = append(found, name)
		}
	}
	return found
}

// quarters names the colours in the corners: top left, top right, bottom left,
// bottom right.
func quarters(m image.Image) string {
	b, out := m.Bounds(), ""
	for _, p := range []image.Point{{b.Dx() / 4, b.Dy() / 4}, {b.Dx() * 3 / 4, b.Dy() / 4}, {b.Dx() / 4, b.Dy() * 3 / 4}, {b.Dx() * 3 / 4, b.Dy() * 3 / 4}} {
		r, g, bl, _ := m.At(b.Min.X+p.X, b.Min.Y+p.Y).RGBA()
		const half = 0x7fff
		switch {
		case r > half && g > half && bl > half:
			out += "W"
		case r > half && g > half:
			out += "Y"
		case r > half:
			out += "R"
		case g > half:
			out += "G"
		default:
			out += "B"
		}
	}
	return out
}

func TestMetadataIsRemoved(t *testing.T) {
	for _, name := range []string{"camera.jpg", "progressive.jpg", "camera.png", "camera.webp", "lossless.webp"} {
		t.Run(name, func(t *testing.T) {
			in := fixture(t, name)
			if len(traces(in)) == 0 {
				t.Fatal("the picture has nothing to remove")
			}
			c := check(in)
			if c.kind != Image || !c.clean || c.reason != "" {
				t.Fatalf("kind %s, reason %q, clean %v", c.kind, c.reason, c.clean)
			}
			if left := traces(c.content); len(left) > 0 {
				t.Errorf("still there: %v", left)
			}
			if c.width != 32 || c.height != 48 {
				t.Errorf("the right way up it is 32 × 48, not %d × %d", c.width, c.height)
			}
			var f format
			for _, f = range formats {
				if f.matches(in) {
					break
				}
			}
			// The picture itself is the same, and still says how to turn it.
			before, err1 := f.decode(in)
			after, err2 := f.decode(c.content)
			if err1 != nil || err2 != nil {
				t.Fatal(err1, err2)
			}
			a, b := image.NewRGBA(before.Bounds()), image.NewRGBA(after.Bounds())
			draw.Draw(a, a.Rect, before, image.Point{}, draw.Src)
			draw.Draw(b, b.Rect, after, image.Point{}, draw.Src)
			if !bytes.Equal(a.Pix, b.Pix) {
				t.Error("the pixels changed")
			}
			again, orientation, err := f.strip(c.content)
			if err != nil || orientation != 6 || !bytes.Equal(again, c.content) {
				t.Errorf("orientation %d, want 6; the same again: %v; %v", orientation, bytes.Equal(again, c.content), err)
			}
			if bytes.Contains(in, []byte("ICC_PROFILE")) != bytes.Contains(c.content, []byte("ICC_PROFILE")) {
				t.Error("the colour profile is gone")
			}
			// The preview is turned already, and has no metadata at all.
			small, err := jpeg.Decode(bytes.NewReader(c.preview))
			if err != nil {
				t.Fatal(err)
			}
			want := "BRYG"
			if strings.HasPrefix(name, "lossless") || strings.HasSuffix(name, ".png") {
				want = "BRWG" // what is transparent becomes white
			}
			if got := quarters(small); got != want || small.Bounds().Dx() != 32 {
				t.Errorf("preview: %s, want %s, %v", got, want, small.Bounds())
			}
		})
	}
	if c := check(fixture(t, "plain.jpg")); c.kind != Image || c.preview != nil || c.width != 48 {
		t.Errorf("a small upright image needs no preview: %s, %d bytes, width %d", c.kind, len(c.preview), c.width)
	}
}

func TestTurn(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for i, c := range []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}} {
		draw.Draw(m, image.Rect(0, 0, 2, 1).Add(image.Pt(i%2*2, i/2)), image.NewUniform(c), image.Point{}, draw.Src)
	}
	for i, want := range []string{"RGBY", "GRYB", "YBGR", "BYRG", "RBGY", "BRYG", "YGBR", "GYRB"} {
		out := turn(m, i+1)
		if got := quarters(out); got != want || (out.Rect.Dx() == 2) != (i+1 >= 5) {
			t.Errorf("orientation %d: %s %v, want %s", i+1, got, out.Rect, want)
		}
	}
}

func TestShrink(t *testing.T) {
	// Columns of black and white become grey, whatever the ratio.
	m := image.NewGray(image.Rect(0, 0, 3000, 30))
	for i := range m.Pix {
		m.Pix[i] = uint8(i % 2 * 255)
	}
	out := shrink(m, 1000, 10)
	for x := range 1000 {
		if v := out.Pix[out.PixOffset(x, 5)]; v < 84 || v > 171 {
			t.Fatalf("column %d is %d", x, v)
		}
	}
	white := image.NewGray(image.Rect(0, 0, 2777, 1999))
	for i := range white.Pix {
		white.Pix[i] = 255
	}
	for i, v := range shrink(white, 2000, 1439).Pix {
		if v != 255 {
			t.Fatalf("byte %d of a white picture is %d", i, v)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, white); err != nil {
		t.Fatal(err)
	}
	c := check(b.Bytes())
	small, err := jpeg.DecodeConfig(bytes.NewReader(c.preview))
	if err != nil || small.Width != 2000 || small.Height != 1439 || c.width != 2777 {
		t.Errorf("preview %d × %d of %d, %v", small.Width, small.Height, c.width, err)
	}
}

func TestKinds(t *testing.T) {
	jpg, pic := fixture(t, "camera.jpg"), fixture(t, "camera.png")
	exe := append([]byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xff\xff\x00\x00"), make([]byte, 100)...)
	for name, c := range map[string]struct {
		in                      []byte
		kind, mediaType, reason string
		clean                   bool
	}{
		"html":            {[]byte("<!doctype html><script>alert(1)</script>"), Text, "text/plain", "", true},
		"svg":             {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), Text, "text/plain", "", true},
		"script":          {[]byte("#!/bin/sh\necho hello\n"), Text, "text/plain", "", true},
		"log with colour": {[]byte("\x1b[31mfailed\x1b[0m\r\n"), Text, "text/plain", "", true},
		"BMW":             {[]byte("BMW is a word"), Text, "text/plain", "", true},
		"empty":           {nil, Text, "text/plain", "", true},
		"program":         {exe, Other, "application/octet-stream", "", false},
		"pdf":             {[]byte("%PDF-1.7\nghp_abcdefghijklmnopqrstuvwxyz0123"), Other, "application/pdf", "", false},
		"zip":             {[]byte("PK\x03\x04\x14\x00\x00\x00"), Other, "application/zip", "", false},
		"voice":           {[]byte("OggS\x00\x02\x00\x00"), Other, "application/ogg", "", false},
		"latin-1":         {[]byte("gr\xfc\xdfe"), Other, "application/octet-stream", "", false},
		"utf-16":          {[]byte("\xff\xfeh\x00i\x00"), Other, "application/octet-stream", "", false},
		"gif":             {fixture(t, "animated.gif"), Image, "image/gif", "", false},
		"animated webp":   {fixture(t, "animated.webp"), Other, "image/webp", ReasonDamaged, false},
		"half a jpeg":     {jpg[:len(jpg)/3], Other, "image/jpeg", ReasonDamaged, false},
		"half a png":      {pic[:len(pic)-40], Other, "image/png", ReasonDamaged, false},
		"program as png":  {append([]byte(pngSignature), exe...), Other, "image/png", ReasonDamaged, false},
		"html as gif":     {[]byte("GIF89a\x10\x00\x10\x00<script>alert(1)</script>"), Other, "image/gif", ReasonDamaged, false},
	} {
		got := check(c.in)
		if got.kind != c.kind || got.mediaType != c.mediaType || got.reason != c.reason || got.clean != c.clean {
			t.Errorf("%s: %s %s %q clean %v", name, got.kind, got.mediaType, got.reason, got.clean)
		}
		if !bytes.Equal(got.content, c.in) {
			t.Errorf("%s: the content changed", name)
		}
	}
	// What is hidden behind the end of an image is not kept.
	if c := check(append(bytes.Clone(pic), "PK\x03\x04 hidden"...)); c.kind != Image || bytes.Contains(c.content, []byte("hidden")) {
		t.Errorf("%s keeps what follows the image", c.kind)
	}
}

// A small file that unpacks to more than there is memory for is kept, but not
// decoded: the ones here have no pixels, so an attempt would call them damaged.
func TestTooManyPixels(t *testing.T) {
	header := func(w, h uint32) []byte {
		d := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
		return pngChunk([]byte(pngSignature), "IHDR", append(d, 8, 2, 0, 0, 0))
	}
	vp8x := append([]byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00"), 0, 0, 0, 0, 0xff, 0x3f, 0, 0xff, 0x3f, 0)
	var real bytes.Buffer
	if err := png.Encode(&real, image.NewPaletted(image.Rect(0, 0, 8000, 6000), color.Palette{color.White, color.Black})); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string][]byte{"png": header(8000, 6000), "widest": header(1<<20, 1<<20), "webp": vp8x, "a real one": real.Bytes()} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		c := check(in)
		runtime.ReadMemStats(&after)
		if c.kind != Other || c.reason != ReasonPixels || !bytes.Equal(c.content, in) {
			t.Errorf("%s: %s %q", name, c.kind, c.reason)
		}
		// A header alone has no structure that can be cleaned.
		if clean := name == "a real one" || name == "webp"; c.clean != clean {
			t.Errorf("%s: clean %v", name, c.clean)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 8<<20 {
			t.Errorf("%s: %d bytes were needed to say no", name, used)
		}
	}
	if c := check(header(8000, 5000)); c.reason != ReasonDamaged {
		t.Errorf("40 megapixels are allowed: %q", c.reason)
	}
}

// What does not begin as its format demands, or has a part that nobody knows but
// the picture needs, is neither opened nor changed.
func TestUnusualStructure(t *testing.T) {
	pic, jpg, webp := fixture(t, "camera.png"), fixture(t, "plain.jpg"), fixture(t, "lossless.webp")
	ihdr := len(pngSignature) + 25
	hidden := append(pngChunk([]byte(pngSignature), "cHRM", make([]byte, 32)), pic[len(pngSignature):]...)
	twice := slices.Concat(pic[:ihdr], pic[len(pngSignature):])
	unknown := append(pngChunk(bytes.Clone(pic[:ihdr]), "ABCD", nil), pic[ihdr:]...)
	scan := bytes.Index(jpg, []byte{0xff, 0xda})
	for name, in := range map[string][]byte{
		"PNG, not the size first": hidden, "PNG with two sizes": twice, "PNG, unknown part": unknown,
		"JPEG, unknown part":        slices.Concat(jpg[:scan], []byte{0xff, 0x01}, jpg[scan:]),
		"WebP, not the image first": append(riffChunk(bytes.Clone(webp[:12]), "ALPH", []byte{0, 0}), webp[12:]...),
	} {
		if strings.HasPrefix(name, "WebP") {
			binary.LittleEndian.PutUint32(in[4:], uint32(len(in)-8))
		}
		if c := check(in); c.kind != Other || c.clean || c.memory != 0 || !bytes.Equal(c.content, in) {
			t.Errorf("%s: %s %q, clean %v", name, c.kind, c.reason, c.clean)
		}
	}
}

// Fill bytes before a restart marker are part of the picture.
func TestRestartWithFillBytes(t *testing.T) {
	scan := []byte{1, 2, 0xff, 0, 3, 0xff, 0xff, 0xd0, 4, 0xff, 0xff, 0xff, 0xd1, 5, 0xff, 0, 6}
	in := append(frame(0xc0, 20000, 20000, 0x11), scan...)
	in = append(append(in, 0xff), 0xff, 0xd9) // and one before the end
	c := check(in)
	if c.reason != ReasonPixels || !c.clean || !bytes.Contains(c.content, scan) || !bytes.HasSuffix(c.content, []byte{6, 0xff, 0xd9}) {
		t.Errorf("%q, clean %v: % x", c.reason, c.clean, c.content)
	}
}

func TestScanBomb(t *testing.T) {
	b := fixture(t, "progressive.jpg")
	end := bytes.LastIndex(b, []byte{0xff, 0xd9})
	last := bytes.LastIndex(b[:end], []byte{0xff, 0xda})
	bomb := append(bytes.Clone(b[:end]), bytes.Repeat(b[last:end], maxScans)...)
	if c := check(append(bomb, 0xff, 0xd9)); c.reason != ReasonDamaged {
		t.Errorf("%s %q", c.kind, c.reason)
	}
}

func TestSecretsInText(t *testing.T) {
	c := check([]byte("a=1\ntoken=ghp_abcdefghijklmnopqrstuvwxyz0123\nb=2 xoxb-1234567890-abc\n"))
	if c.secrets != 2 || !c.clean || string(c.content) != "a=1\ntoken=[removed]\nb=2 [removed]\n" {
		t.Errorf("%d removed: %q", c.secrets, c.content)
	}
	// Whether this is a part of a key nobody can say.
	if c := check([]byte("-----BEGIN PRIVATE KEY----- in a log\napp: q8Rz\n")); c.clean || c.kind != Text {
		t.Errorf("%s, clean %v: %q", c.kind, c.clean, c.content)
	}
}

func TestCleanName(t *testing.T) {
	const turnAround = "\xe2\x80\xae" // writes what follows from right to left
	for in, want := range map[string]string{
		"photo.jpg":                        "photo.jpg",
		"../../etc/passwd":                 "passwd",
		`C:\Users\alice\notes.txt`:         "notes.txt",
		"a\r\nSet-Cookie: x.txt":           "aSet-Cookie: x.txt",
		"invoice" + turnAround + "gnp.exe": "invoicegnp.exe",
		"  ":                               "file",
		"..":                               "file",
		"":                                 "file",
		"bad\xffname.txt":                  "badname.txt",
		"žalias paveikslėlis.png":          "žalias paveikslėlis.png",
		strings.Repeat("ä", 300) + ".jpeg": strings.Repeat("ä", 195) + ".jpeg",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Whatever comes in, check answers, and claims to have cleaned only what it did.
func FuzzCheck(f *testing.F) {
	list, err := os.ReadDir("testdata")
	if err != nil {
		f.Fatal(err)
	}
	for _, e := range list {
		if !e.IsDir() {
			f.Add(fixture(f, e.Name()))
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		c := check(b)
		if c.kind == Image && c.reason != "" || c.kind == Other && c.clean && c.reason != ReasonPixels {
			t.Errorf("%s %q %v", c.kind, c.reason, c.clean)
		}
	})
}
