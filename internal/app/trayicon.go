package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// defaultTrayIcon draws a 32x32 rounded tile in the app's accent color with a
// white arrow, so it reads on light and dark taskbars alike.
func defaultTrayIcon() []byte {
	const n = 32
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	accent := color.NRGBA{R: 0x40, G: 0x9E, B: 0xFF, A: 0xFF}
	white := color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	const r = 7
	for y := range n {
		for x := range n {
			if !insideRounded(x, y, n, r) {
				continue
			}
			img.SetNRGBA(x, y, accent)
			// An upward chevron in the middle.
			dx, dy := x-15, y-15
			if dy >= -6 && dy <= 5 && abs(dx) >= -dy-6 && abs(dx) <= -dy-3 {
				img.SetNRGBA(x, y, white)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

func insideRounded(x, y, n, r int) bool {
	cx := min(max(x, r), n-1-r)
	cy := min(max(y, r), n-1-r)
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
