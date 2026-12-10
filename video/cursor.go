package video

import (
	"image"
	"image/color"
	"math"
)

// Cursor and click-ripple painting, in output (already scaled) pixels. The
// arrow is the familiar macOS-style pointer Burp recordings usually show:
// black fill, white edge, soft shadow, about 19px tall at 1x.

var cursorPoly = [][2]float64{
	{0, 0}, {0, 16.2}, {4.2, 12.6}, {6.6, 19.6}, {9.4, 18.4}, {6.9, 11.8}, {11.8, 11.8},
}

func pointInPoly(px, py float64, poly [][2]float64) bool {
	inside := false
	for i := 0; i < len(poly); i++ {
		j := (i + 1) % len(poly)
		xi, yi := poly[i][0], poly[i][1]
		xj, yj := poly[j][0], poly[j][1]
		if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

func blendPx(img *image.NRGBA, x, y int, c color.NRGBA, cov float64) {
	if cov <= 0 || !image.Pt(x, y).In(img.Rect) {
		return
	}
	old := img.NRGBAAt(x, y)
	mix := func(a, b uint8) uint8 { return uint8(math.Round(float64(a)*(1-cov) + float64(b)*cov)) }
	img.SetNRGBA(x, y, color.NRGBA{mix(old.R, c.R), mix(old.G, c.G), mix(old.B, c.B), 0xff})
}

func distToSegment(px, py, x0, y0, x1, y1 float64) float64 {
	dx, dy := x1-x0, y1-y0
	t := 0.0
	if l2 := dx*dx + dy*dy; l2 > 0 {
		t = max(0, min(1, ((px-x0)*dx+(py-y0)*dy)/l2))
	}
	return math.Hypot(px-(x0+t*dx), py-(y0+t*dy))
}

func distToPoly(px, py float64, poly [][2]float64) float64 {
	d := math.Inf(1)
	for i := 0; i < len(poly); i++ {
		j := (i + 1) % len(poly)
		d = min(d, distToSegment(px, py, poly[i][0], poly[i][1], poly[j][0], poly[j][1]))
	}
	return d
}

// drawCursor paints the pointer with its tip at (x, y); size is its height.
// The outline is every sample within a fixed distance of the arrow's edge,
// so it stays one even black line at any size. A pressed pointer shrinks a
// touch, the way a real click reads on video.
func drawCursor(img *image.NRGBA, x, y, size float64, pressed bool) {
	if pressed {
		size *= 0.92
	}
	s := size / 20
	// The macOS pointer Burp captures show: black fill, white edge. On
	// Burp's white panels the edge vanishes and the black arrow remains,
	// which is exactly how it reads in a real recording.
	white := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	black := color.NRGBA{0x10, 0x10, 0x10, 0xff}
	shadow := color.NRGBA{0x40, 0x40, 0x40, 0xff}
	const outline = 1.3 // white edge outside the fill, in output pixels

	x0, y0 := int(math.Floor(x-outline-2)), int(math.Floor(y-outline-2))
	x1, y1 := int(math.Ceil(x+13*s+outline+4)), int(math.Ceil(y+size+outline+4))
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			var covWhite, covBlack, covShadow float64
			for sy := 0; sy < 3; sy++ {
				for sx := 0; sx < 3; sx++ {
					fx := float64(px) + (float64(sx)+0.5)/3
					fy := float64(py) + (float64(sy)+0.5)/3
					lx, ly := (fx-x)/s, (fy-y)/s
					dEdge := distToPoly(lx, ly, cursorPoly) * s
					switch {
					case pointInPoly(lx, ly, cursorPoly):
						covBlack += 1.0 / 9
					case dEdge <= outline:
						covWhite += 1.0 / 9
					}
					sx2, sy2 := (fx-x-2)/s, (fy-y-3)/s
					if pointInPoly(sx2, sy2, cursorPoly) {
						covShadow += 1.0 / 9
					}
				}
			}
			blendPx(img, px, py, shadow, covShadow*0.22)
			blendPx(img, px, py, white, covWhite)
			blendPx(img, px, py, black, covBlack)
		}
	}
}

// drawRipple is the expanding ring some recording tools stamp on a click.
// Off unless asked: a real Burp recording has no ring, only the button.
func drawRipple(img *image.NRGBA, cx, cy, r, alpha float64) {
	c := color.NRGBA{0xd6, 0x56, 0x2a, 0xff}
	x0, y0 := int(cx-r-4), int(cy-r-4)
	x1, y1 := int(cx+r+4), int(cy+r+4)
	for py := y0; py <= y1; py++ {
		for px := x0; px <= x1; px++ {
			d := math.Hypot(float64(px)+0.5-cx, float64(py)+0.5-cy)
			blendPx(img, px, py, c, clamp01(1.6-math.Abs(d-r)+0.5)*alpha)
		}
	}
}

func clamp01(v float64) float64 { return max(0, min(1, v)) }
