package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
)

// decodeMemory is what the decoder of the standard library or of x/image may
// allocate for an image, rounded up. It reads content as it is after stripping.
func decodeMemory(mediaType string, b []byte, size image.Config) int64 {
	// Decoders work in blocks, so they round the sides up.
	pixels := int64(size.Width+32) * int64(size.Height+32)
	switch mediaType {
	case "image/png":
		return pixels * pngBytes(b, size.ColorModel)
	case "image/jpeg":
		return int64(float64(pixels) * jpegBytes(b))
	case "image/webp":
		switch {
		case bytes.Contains(b, []byte("ALPH")): // transparency beside the colours
			return pixels * 12
		case bytes.Contains(b, []byte("VP8L")): // lossless, with a second copy
			return pixels * 8
		}
		return pixels * 2
	}
	return pixels * 2 // a GIF, which may be interlaced
}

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
	if len(b) > interlace && b[interlace] != 0 {
		n *= 2
	}
	return n
}

// jpegBytes is the memory for one pixel, from the frame header. A progressive
// JPEG keeps four more bytes for each sample until its last scan, and one with
// four colours, or with red, green and blue, is converted into a second image.
func jpegBytes(b []byte) (most float64) {
	adobe := false
	for i := 2; i+4 <= len(b) && b[i] == 0xff; {
		marker, n := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		data := b[i+4 : i+2+n]
		i += 2 + n
		switch {
		case marker == 0xee:
			adobe = true
		case marker >= 0xc0 && marker <= 0xc2 && len(data) >= 6:
			count := int(data[5])
			if count < 1 || count > 4 || len(data) < 6+3*count {
				continue
			}
			samples, widest, highest, rgb := 0, 1, 1, count == 3
			for c := range count {
				h, v := int(data[7+3*c]>>4), int(data[7+3*c]&15)
				samples, widest, highest = samples+h*v, max(widest, h), max(highest, v)
				rgb = rgb && data[6+3*c] == "RGB"[c]
			}
			perPixel := float64(samples) / float64(widest*highest)
			need := min(float64(count), 3) // the image itself, at most in full
			// The usual halved colours take less.
			if count == 3 && data[10] == 0x11 && data[13] == 0x11 {
				need = perPixel
			}
			if count == 4 {
				need += 1 + 4
			}
			if rgb || adobe && count == 3 {
				need += 4
			}
			if marker == 0xc2 {
				need += 4 * perPixel
			}
			most = max(most, need)
		case marker == 0xda:
			return max(most, 1)
		}
	}
	return max(most, 1)
}
