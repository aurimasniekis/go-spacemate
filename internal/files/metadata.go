package files

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"slices"
)

// The functions here cut metadata out of images without decoding or
// compressing them again: position, camera, comments, embedded thumbnails and
// whatever follows the end of the image. They keep what the picture needs to
// look right, by a list of what is known, so a new kind of metadata goes too.
// Of the Exif data only the orientation stays, 1 to 8.

var errFormat = errors.New("the image is damaged")

// maxScans bounds how often a progressive JPEG paints over itself. Each scan may
// be tiny in the file and still costs a pass over all pixels.
const maxScans = 100

func stripJPEG(b []byte) (out []byte, orientation int, err error) {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return nil, 0, errFormat
	}
	// What is kept goes into one buffer, so a large file is copied once.
	out = append(make([]byte, 0, len(b)+64), 0xff, 0xd8)
	head := len(out) // where the orientation goes
	scans := 0
	for i := 2; ; {
		// Garbage and fill bytes between segments are skipped, as decoders do.
		for i < len(b) && b[i] != 0xff {
			i++
		}
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return nil, 0, errFormat // no end
		}
		marker := b[i]
		i++
		if marker == 0xd9 {
			break
		}
		if marker == 0 || marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		if marker < 0xc0 || marker == 0xc8 || marker == 0xde || marker == 0xdf || marker >= 0xf0 && marker <= 0xfd {
			return nil, 0, errFormat // nobody knows what would be lost with it
		}
		if i+2 > len(b) {
			return nil, 0, errFormat
		}
		n := int(binary.BigEndian.Uint16(b[i:]))
		if n < 2 || i+n > len(b) {
			return nil, 0, errFormat
		}
		data := b[i+2 : i+n]
		i += n
		switch {
		case marker == 0xe0 && len(out) == 2 && len(data) >= 14 && bytes.HasPrefix(data, []byte("JFIF\x00")):
			out = segment(out, marker, append(bytes.Clone(data[:12]), 0, 0)) // without its thumbnail
			head = len(out)
		case marker == 0xe1 && bytes.HasPrefix(data, []byte("Exif\x00\x00")) && orientation == 0:
			orientation = tiffOrientation(data[6:])
		case marker == 0xe2 && bytes.HasPrefix(data, []byte("ICC_PROFILE\x00")):
			out = segment(out, marker, data)
		case marker == 0xee && bytes.HasPrefix(data, []byte("Adobe")) && len(data) >= 12:
			out = segment(out, marker, data[:12])
		case marker == 0xda:
			if scans++; scans > maxScans {
				return nil, 0, errFormat
			}
			out = segment(out, marker, data)
			end := scanEnd(b, i)
			if end < 0 {
				return nil, 0, errFormat
			}
			out = append(out, b[i:end]...)
			i = end
		case marker >= 0xc0 && marker <= 0xcf || marker >= 0xdb && marker <= 0xdd: // frame, tables, restart interval
			out = segment(out, marker, data)
		}
	}
	out = append(out, 0xff, 0xd9)
	if orientation > 1 {
		out = slices.Insert(out, head, segment(nil, 0xe1, append([]byte("Exif\x00\x00"), orientationTIFF(orientation)...))...)
	}
	return out, max(orientation, 1), nil
}

// scanEnd finds the marker that ends the scan data at i, or returns -1. A
// restart marker belongs to the data, also with fill bytes before it.
func scanEnd(b []byte, i int) int {
	for {
		n := bytes.IndexByte(b[i:], 0xff)
		if n < 0 {
			return -1
		}
		i += n
		next := i
		for next < len(b) && b[next] == 0xff {
			next++
		}
		if next == len(b) {
			return -1
		}
		if b[next] != 0 && (b[next] < 0xd0 || b[next] > 0xd7) {
			return i
		}
		i = next + 1
	}
}

func segment(out []byte, marker byte, data []byte) []byte {
	out = binary.BigEndian.AppendUint16(append(out, 0xff, marker), uint16(len(data)+2))
	return append(out, data...)
}

const pngSignature = "\x89PNG\r\n\x1a\n"

func stripPNG(b []byte) (out []byte, orientation int, err error) {
	if !bytes.HasPrefix(b, []byte(pngSignature)) {
		return nil, 0, errFormat
	}
	out = append(make([]byte, 0, len(b)+64), pngSignature...)
	head := len(out) // where the orientation goes: after IHDR
	for i := len(pngSignature); ; {
		if i+12 > len(b) {
			return nil, 0, errFormat
		}
		n := int64(binary.BigEndian.Uint32(b[i:]))
		if n > int64(len(b)-i-12) {
			return nil, 0, errFormat
		}
		end := i + 12 + int(n)
		chunk, name, data := b[i:end], string(b[i+4:i+8]), b[i+8:end-4]
		i = end
		if first := len(out) == len(pngSignature); first != (name == "IHDR") {
			return nil, 0, errFormat // the size comes first, and once
		}
		switch name {
		case "IHDR":
			out = append(out, chunk...)
			head = len(out)
		case "PLTE", "IDAT", "tRNS", "cHRM", "gAMA", "iCCP", "sBIT", "sRGB", "bKGD", "pHYs", "cICP", "mDCV", "cLLI", "acTL", "fcTL", "fdAT":
			out = append(out, chunk...)
		case "eXIf":
			if orientation == 0 {
				orientation = tiffOrientation(data)
			}
		}
		if name == "IEND" {
			out = append(out, chunk...)
			break
		}
		if name[0] >= 'A' && name[0] <= 'Z' && !slices.Contains([]string{"IHDR", "PLTE", "IDAT"}, name) {
			return nil, 0, errFormat // the picture is not complete without it
		}
	}
	if orientation > 1 {
		out = slices.Insert(out, head, pngChunk(nil, "eXIf", orientationTIFF(orientation))...)
	}
	return out, max(orientation, 1), nil
}

func pngChunk(out []byte, name string, data []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
	start := len(out)
	out = append(append(out, name...), data...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[start:]))
}

func stripWebP(b []byte) (out []byte, orientation int, err error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
		return nil, 0, errFormat
	}
	size := int64(binary.LittleEndian.Uint32(b[4:])) + 8
	if size < 12 || size > int64(len(b)) {
		return nil, 0, errFormat
	}
	b = b[:size]
	out = append(make([]byte, 0, len(b)+64), b[:12]...)
	flags := -1 // where the extended header keeps its flags
	for i := 12; i+8 <= len(b); {
		name, n := string(b[i:i+4]), int64(binary.LittleEndian.Uint32(b[i+4:]))
		if n > int64(len(b)-i-8) {
			return nil, 0, errFormat
		}
		data := b[i+8 : i+8+int(n)]
		i += 8 + int(n+n&1)
		if len(out) == 12 && !slices.Contains([]string{"VP8X", "VP8 ", "VP8L"}, name) {
			return nil, 0, errFormat
		}
		switch name {
		case "VP8X":
			if len(data) < 10 || flags >= 0 {
				return nil, 0, errFormat
			}
			flags = len(out) + 8
			out = riffChunk(out, name, data)
		case "VP8 ", "VP8L", "ALPH", "ICCP", "ANIM", "ANMF":
			out = riffChunk(out, name, data)
		case "EXIF":
			if orientation == 0 {
				orientation = tiffOrientation(bytes.TrimPrefix(data, []byte("Exif\x00\x00")))
			}
		}
	}
	const exif, xmp = 1 << 3, 1 << 2
	if flags < 0 {
		orientation = 0 // the simple format has no metadata, so nobody looks at it
	} else {
		out[flags] &^= exif | xmp
		if orientation > 1 {
			out[flags] |= exif
			out = riffChunk(out, "EXIF", orientationTIFF(orientation))
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, max(orientation, 1), nil
}

func riffChunk(out []byte, name string, data []byte) []byte {
	out = binary.LittleEndian.AppendUint32(append(out, name...), uint32(len(data)))
	out = append(out, data...)
	if len(data)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

const orientationTag = 0x0112

// tiffOrientation finds the orientation in Exif data; 0: there is none.
func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 0
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch string(b[:4]) {
	case "II*\x00":
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 0
	}
	at := int64(order.Uint32(b[4:]))
	if at+2 > int64(len(b)) {
		return 0
	}
	n := int(order.Uint16(b[at:]))
	for e := b[at+2:]; n > 0 && len(e) >= 12; n, e = n-1, e[12:] {
		if order.Uint16(e) == orientationTag {
			if v := order.Uint16(e[8:]); order.Uint16(e[2:]) == 3 && v >= 1 && v <= 8 {
				return int(v)
			}
			return 0
		}
	}
	return 0
}

// orientationTIFF is Exif data with an orientation and nothing else.
func orientationTIFF(o int) []byte {
	b := []byte("II*\x00\x08\x00\x00\x00\x01\x00")
	for _, v := range []uint16{orientationTag, 3, 1, 0, uint16(o), 0, 0, 0} {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	return b
}
