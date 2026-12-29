package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// listPicture draws a list of the app with some items, like a screenshot that
// somebody would add.
func listPicture(items int) []byte {
	const width, height = 480, 640
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	fill := func(x, y, w, h int, c color.Color) {
		draw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(c), image.Point{}, draw.Src)
	}
	violet, gray := color.RGBA{0x7c, 0x5c, 0xff, 0xff}, color.RGBA{0xc9, 0xcd, 0xd6, 0xff}
	fill(0, 0, width, height, color.RGBA{0xf4, 0xf5, 0xf8, 0xff})
	fill(0, 0, width, 88, violet)
	fill(32, 36, 160, 18, color.White)
	for i := range items {
		y := 112 + i*84
		fill(24, y, width-48, 68, color.White)
		fill(44, y+22, 24, 24, violet)
		fill(88, y+18, 150+i*37%130, 12, color.RGBA{0x4b, 0x50, 0x5e, 0xff})
		fill(88, y+40, 90+i*53%80, 10, gray)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err) // memory does not fail
	}
	return b.Bytes()
}
