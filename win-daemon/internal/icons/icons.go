package icons

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

const iconSize = 32

var (
	colorOnline       = color.NRGBA{R: 16, G: 185, B: 129, A: 255}  // #10B981
	colorReconnecting = color.NRGBA{R: 245, G: 158, B: 11, A: 255}  // #F59E0B
	colorPaused       = color.NRGBA{R: 100, G: 116, B: 139, A: 255} // #64748B
	colorError        = color.NRGBA{R: 239, G: 68, B: 68, A: 255}   // #EF4444
	colorWhite        = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
)

// OnlinePNG returns a 32x32 green Wi-Fi status icon encoded as PNG.
func OnlinePNG() []byte {
	return renderBadge(colorOnline, drawWifiGlyph)
}

// ReconnectingPNG returns a 32x32 amber reconnecting status icon encoded as PNG.
func ReconnectingPNG() []byte {
	return renderBadge(colorReconnecting, drawSyncRingGlyph)
}

// PausedPNG returns a 32x32 gray paused status icon encoded as PNG.
func PausedPNG() []byte {
	return renderBadge(colorPaused, drawPauseGlyph)
}

// ErrorPNG returns a 32x32 red error status icon encoded as PNG.
func ErrorPNG() []byte {
	return renderBadge(colorError, drawErrorGlyph)
}

func renderBadge(bg color.NRGBA, glyph func(x, y float64) float64) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, iconSize, iconSize))
	cx, cy := float64(iconSize-1)/2.0, float64(iconSize-1)/2.0
	radius := 14.5

	for py := 0; py < iconSize; py++ {
		for px := 0; px < iconSize; px++ {
			x := float64(px)
			y := float64(py)
			dist := math.Hypot(x-cx, y-cy)
			bgAlpha := clamp01(radius + 0.7 - dist)
			if bgAlpha <= 0 {
				continue
			}

			gAlpha := clamp01(glyph(x, y))
			c := blendOver(bg, colorWhite, gAlpha)
			c.A = uint8(math.Round(float64(c.A) * bgAlpha))
			img.SetNRGBA(px, py, c)
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func drawWifiGlyph(x, y float64) float64 {
	cx, cy := 15.5, 22.0
	dx := x - cx
	dy := y - cy
	dist := math.Hypot(dx, dy)

	// Center dot
	alpha := clamp01(2.2 - dist)

	// Upper fan arcs (angle within [-48 deg, +48 deg] upward)
	if dy < -0.5 {
		angle := math.Abs(math.Atan2(dx, -dy))
		if angle <= 0.85 {
			edgeFeather := clamp01((0.85 - angle) * 6.0)
			for _, r := range []float64{6.5, 11.2} {
				ring := clamp01(1.35 - math.Abs(dist-r))
				alpha = math.Max(alpha, ring*edgeFeather)
			}
		}
	}
	return alpha
}

func drawSyncRingGlyph(x, y float64) float64 {
	cx, cy := 15.5, 15.5
	dx := x - cx
	dy := y - cy
	dist := math.Hypot(dx, dy)
	ring := clamp01(1.5 - math.Abs(dist-7.5))
	// Small gap on top-right to suggest spinning/syncing
	if dx > 1.5 && dy < -1.5 && math.Abs(dx+dy) < 5.0 {
		ring *= 0.25
	}
	// Center dot
	dot := clamp01(2.2 - dist)
	return math.Max(ring, dot)
}

func drawPauseGlyph(x, y float64) float64 {
	if y < 9.5 || y > 21.5 {
		return 0
	}
	leftBar := clamp01(1.8 - math.Abs(x-12.0))
	rightBar := clamp01(1.8 - math.Abs(x-19.0))
	vEdge := math.Min(clamp01(y-9.0), clamp01(22.0-y))
	return math.Max(leftBar, rightBar) * vEdge
}

func drawErrorGlyph(x, y float64) float64 {
	// Exclamation bar
	bar := 0.0
	if y >= 7.5 && y <= 17.5 {
		vEdge := math.Min(clamp01(y-7.0), clamp01(18.0-y))
		bar = clamp01(1.7-math.Abs(x-15.5)) * vEdge
	}
	// Bottom dot
	dot := clamp01(2.0 - math.Hypot(x-15.5, y-21.5))
	return math.Max(bar, dot)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func blendOver(dst, src color.NRGBA, alpha float64) color.NRGBA {
	if alpha <= 0 {
		return dst
	}
	if alpha >= 1 {
		return src
	}
	inv := 1 - alpha
	return color.NRGBA{
		R: uint8(math.Round(float64(dst.R)*inv + float64(src.R)*alpha)),
		G: uint8(math.Round(float64(dst.G)*inv + float64(src.G)*alpha)),
		B: uint8(math.Round(float64(dst.B)*inv + float64(src.B)*alpha)),
		A: dst.A,
	}
}
