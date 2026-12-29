package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"

	"github.com/aurimasniekis/go-spacemate/internal/settings"
)

// What Save and Open need memory for, and what bounds it. Memory that is not used any
// more counts until it is given back, see Service.used.
//
//   - Reading: a buffer of the announced size, all together readingBytes.
//   - Cleaning a text: nothing in proportion, it is done within that buffer.
//   - Cutting metadata out of an image, decoding and reducing it: one image at a
//     time, at most maxDecodeMemory and previewMemory.
//   - Storing: one file at a time, because the database has one writer. It
//     copies the file twice.
//   - Reading back: one file at a time from the database (Service.loading), so
//     about twice the largest file, whoever asks and however many. It is sent
//     from a temporary file.
//
// An upload is written to a temporary file first and read by Save from there,
// so a slow connection holds no memory. transfer.go bounds the disk.
//
// The largest file that can be set takes all of readingBytes, so nothing else
// is read next to it.
const (
	// readingBytes is how much of uploads is held at the same time.
	readingBytes = settings.MaxFileMB * mb
	// slack is room for an orientation that takes more bytes than before.
	slack = 64
	// maxDecodeMemory holds what one image needs while it is opened: what its
	// decoder takes, and its file twice, read and cleaned.
	maxDecodeMemory = 300 * mb
	// previewMemory is for the reduced copy, once more turned, and compressed.
	previewMemory = 50 * mb
	// freeAbove is how much unused memory may wait for the garbage collector.
	freeAbove = 32 * mb
)

// decodeMemory is what the decoder of the standard library or of x/image
// allocates for an image, all in all and rounded up. content is what the
// functions in metadata.go return, so its structure is in order, and size is
// what the decoder says about the same content.
func decodeMemory(mediaType string, content []byte, size image.Config) int64 {
	// Decoders work in blocks, so they round the sides up.
	pixels := int64(size.Width+32) * int64(size.Height+32)
	switch mediaType {
	case "image/png":
		return pixels * pngBytes(content, size.ColorModel)
	case "image/jpeg":
		return int64(float64(pixels) * jpegBytes(content))
	case "image/webp":
		return webpMemory(content, pixels)
	}
	return pixels * 2 // a GIF, which may be interlaced
}

// pngBytes is the memory for one pixel. The first chunk is IHDR.
func pngBytes(b []byte, model color.Model) int64 {
	n := int64(4)
	switch model {
	case color.Gray16Model, color.RGBA64Model, color.NRGBA64Model:
		n = 8 // 16 bits for each colour
	}
	if _, ok := model.(color.Palette); ok {
		n = 1
	}
	// An interlaced image is decoded in parts, each an image of its own.
	const interlace = len(pngSignature) + 8 + 12
	if len(b) <= interlace || b[interlace] != 0 {
		n *= 2
	}
	return n
}

// jpegBytes is the memory for one pixel, from the frame header, of which there
// is one. A progressive JPEG keeps four more bytes for each sample until its last
// scan, and one with four colours, or with red, green and blue, is converted into
// a second image.
func jpegBytes(b []byte) float64 {
	const most = 3 + 4 + 4*3
	for i := 2; i+4 <= len(b) && b[i] == 0xff && b[i+1] != 0xda; {
		marker, n := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		data := b[i+4 : i+2+n]
		i += 2 + n
		if marker < 0xc0 || marker > 0xc2 {
			continue
		}
		if len(data) < 6 || data[5] < 1 || data[5] > 4 || len(data) < 6+3*int(data[5]) {
			break
		}
		count := int(data[5])
		samples, widest, highest, rgb := 0, 1, 1, count == 3
		for c := range count {
			h, v := int(data[7+3*c]>>4), int(data[7+3*c]&15)
			samples, widest, highest = samples+h*v, max(widest, h), max(highest, v)
			rgb = rgb && data[6+3*c] == "RGB"[c]
		}
		perPixel := float64(samples) / float64(widest*highest)
		need := min(float64(count), 3) // the image itself, at most in full
		// The usual reduced colours take less. Any others are expanded.
		if count == 3 && data[10] == 0x11 && data[13] == 0x11 && bytes.IndexByte([]byte{0x12, 0x21, 0x22, 0x41, 0x42}, data[7]) >= 0 {
			need = perPixel
		}
		switch {
		case count == 4:
			need += 1 + 4
		// Only a JPEG that begins with JFIF never has these colours. Another
		// may say so anywhere, even after its picture.
		case count == 3 && b[3] != 0xe0 && (rgb || bytes.Contains(b, []byte("\xff\xee\x00\x0eAdobe"))):
			need += 4
		}
		if marker == 0xc2 {
			need += 4 * max(perPixel, 1)
		}
		return max(need, 1)
	}
	return most
}

// webpMemory adds up what is opened up to the picture. Lossless data, which
// transparency may be too, takes nine bytes for a pixel: the image, its copy
// after the last step, and three small images that say how to decode it. Its
// code tables do not depend on the size: up to 2600, each of 80 KB.
func webpMemory(b []byte, pixels int64) (sum int64) {
	const tables = 2600 * 80 << 10
	for i := 12; i+8 < len(b); {
		n := int(binary.LittleEndian.Uint32(b[i+4:]))
		data := b[i+8:]
		switch string(b[i : i+4]) {
		case "ALPH":
			sum += pixels
			if data[0]&3 != 0 {
				sum += 9*pixels + tables
			}
		case "VP8L":
			return sum + 9*pixels + tables
		case "VP8 ":
			return sum + 2*pixels + int64(n)
		}
		i += 8 + n + n&1
	}
	return sum
}
