package files

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
)

const (
	// previewEdge is the longest side of a preview: more is reduced again
	// before the assistant sees it, and costs more.
	previewEdge = 2000
	// previewBytes is above what a photograph of that size needs, and what the
	// assistant can be given with one image.
	previewBytes = 3 << 20
)

// preview makes a copy of an image that is small, the right way up and without
// transparency. It returns nil when the image itself, of size bytes, will do.
func preview(m image.Image, orientation, size int) ([]byte, error) {
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	long := max(w, h)
	if long <= previewEdge && orientation <= 1 && size <= previewBytes {
		return nil, nil
	}
	if long > previewEdge {
		w, h = max(1, w*previewEdge/long), max(1, h*previewEdge/long)
	}
	small := turn(shrink(m, w, h), orientation)
	for quality := 85; ; quality -= 25 {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, small, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if b.Len() <= previewBytes || quality <= 35 {
			return b.Bytes(), nil
		}
	}
}

// shrink returns m on white, w by h pixels, which must not be more than it has.
// A pixel becomes the average of the area it covers. It looks at one row at a
// time, so it needs no second copy of a large image.
func shrink(m image.Image, w, h int) *image.RGBA {
	b := m.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	line := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))
	row, sum := make([]float64, 3*w), make([]float64, 3*w)
	fx, fy := float64(b.Dx())/float64(w), float64(b.Dy())/float64(h)
	y := 0
	flush := func() {
		for x := range w {
			i := out.PixOffset(x, y)
			for c := range 3 {
				out.Pix[i+c] = uint8(min(255, sum[3*x+c]/(fx*fy)+0.5))
			}
			out.Pix[i+3] = 255
		}
		clear(sum)
		y++
	}
	for sy := range b.Dy() {
		draw.Draw(line, line.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(line, line.Rect, m, image.Pt(b.Min.X, b.Min.Y+sy), draw.Over)
		clear(row)
		cover(b.Dx(), w, fx, func(sx, x int, part float64) {
			for c := range 3 {
				row[3*x+c] += part * float64(line.Pix[4*sx+c])
			}
		})
		for top := float64(sy); y < h; {
			end, next := float64(sy+1), float64(y+1)*fy
			part := min(end, next) - top
			for i, v := range row {
				sum[i] += part * v
			}
			if next > end {
				break
			}
			flush()
			top = next
		}
	}
	if y < h { // the last row, short of a rounding error
		flush()
	}
	return out
}

// cover calls f for every source pixel and each target pixel it is part of,
// with how much of it is. A target pixel is f source pixels wide.
func cover(source, target int, f float64, each func(s, t int, part float64)) {
	t := 0
	for s := range source {
		for from := float64(s); t < target; t++ {
			end, next := float64(s+1), float64(t+1)*f
			each(s, t, min(end, next)-from)
			if next > end {
				break
			}
			from = next
		}
	}
}

// turn applies an Exif orientation.
func turn(m *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range size.Dy() {
		for x := range size.Dx() {
			sx, sy := x, y
			if orientation >= 5 {
				sx, sy = y, x
			}
			switch orientation {
			case 2, 3, 7, 8:
				sx = w - 1 - sx
			}
			switch orientation {
			case 3, 4, 6, 7:
				sy = h - 1 - sy
			}
			copy(out.Pix[out.PixOffset(x, y):][:4], m.Pix[m.PixOffset(sx, sy):])
		}
	}
	return out
}
