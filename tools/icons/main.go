// Command icons draws the Copyquay app icons from one set of shapes, so the
// PNG and SVG versions always match. Run from the repository root:
//
//	go run ./tools/icons
//
// Every PNG is a full, opaque square: iOS and Android apply their own mask,
// and any transparent pixel would show up as a white or black edge.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
)

// Shapes in a 1024 unit square. The glyph stays inside the central 70 %, so
// the same art works as a maskable Android icon (safe zone: 80 % circle).
const (
	unit   = 1024.0
	sheet  = 392.0 // side of each sheet
	radius = 100.0 // corner radius of each sheet
	stroke = 60.0  // outline width of the back sheet
	offset = 132.0 // how far the front sheet sits down and right
	gap    = 44.0  // background ring that separates the two sheets
)

var (
	background = color.RGBA{0x14, 0x14, 0x15, 0xff}
	backSheet  = color.RGBA{0x6e, 0x6e, 0x74, 0xff}
	frontSheet = color.RGBA{0x5e, 0xb8, 0xff, 0xff}
)

type rect struct{ x, y, w, h, r float64 }

func (q rect) grow(by float64) rect {
	return rect{q.x - by, q.y - by, q.w + 2*by, q.h + 2*by, q.r + by}
}

// distance is the signed distance from (px, py) to the rounded rectangle.
func (q rect) distance(px, py float64) float64 {
	cx, cy := q.x+q.w/2, q.y+q.h/2
	dx := math.Abs(px-cx) - (q.w/2 - q.r)
	dy := math.Abs(py-cy) - (q.h/2 - q.r)
	outside := math.Hypot(math.Max(dx, 0), math.Max(dy, 0))
	return outside + math.Min(math.Max(dx, dy), 0) - q.r
}

func shapes() (back, front rect) {
	start := (unit - sheet - offset) / 2
	back = rect{start, start, sheet, sheet, radius}
	front = rect{start + offset, start + offset, sheet, sheet, radius}
	return back, front
}

func coverage(distance, scale float64) float64 {
	return math.Max(0, math.Min(1, 0.5-distance*scale))
}

func mix(a color.RGBA, b color.RGBA, amount float64) color.RGBA {
	blend := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-amount) + float64(y)*amount)) }
	return color.RGBA{blend(a.R, b.R), blend(a.G, b.G), blend(a.B, b.B), 0xff}
}

func draw(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	back, front := shapes()
	ringOuter := back.grow(stroke / 2)
	ringInner := back.grow(-stroke / 2)
	cut := front.grow(gap)
	scale := float64(size) / unit // pixels per unit
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			px, py := (float64(x)+0.5)/scale, (float64(y)+0.5)/scale
			pixel := background
			ring := math.Min(coverage(ringOuter.distance(px, py), scale), 1-coverage(ringInner.distance(px, py), scale))
			ring *= 1 - coverage(cut.distance(px, py), scale)
			pixel = mix(pixel, backSheet, ring)
			pixel = mix(pixel, frontSheet, coverage(front.distance(px, py), scale))
			img.SetRGBA(x, y, pixel)
		}
	}
	return img
}

func hex(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// svg writes the browser-tab version: same art on a rounded tile.
func svg() string {
	back, front := shapes()
	cut := front.grow(gap)
	f := func(v float64) string { return fmt.Sprintf("%g", math.Round(v*10)/10) }
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024">
  <defs><mask id="m"><rect width="1024" height="1024" fill="#fff"/><rect x="` + f(cut.x) + `" y="` + f(cut.y) + `" width="` + f(cut.w) + `" height="` + f(cut.h) + `" rx="` + f(cut.r) + `"/></mask></defs>
  <rect width="1024" height="1024" rx="232" fill="` + hex(background) + `"/>
  <rect x="` + f(back.x) + `" y="` + f(back.y) + `" width="` + f(back.w) + `" height="` + f(back.h) + `" rx="` + f(back.r) + `" fill="none" stroke="` + hex(backSheet) + `" stroke-width="` + f(stroke) + `" mask="url(#m)"/>
  <rect x="` + f(front.x) + `" y="` + f(front.y) + `" width="` + f(front.w) + `" height="` + f(front.h) + `" rx="` + f(front.r) + `" fill="` + hex(frontSheet) + `"/>
</svg>
`
}

func main() {
	for _, size := range []int{180, 192, 512} {
		name := fmt.Sprintf("web/icons/icon-%d.png", size)
		file, err := os.Create(name)
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(file, draw(size)); err != nil {
			log.Fatal(err)
		}
		if err := file.Close(); err != nil {
			log.Fatal(err)
		}
	}
	if err := os.WriteFile("web/icons/mark.svg", []byte(svg()), 0o644); err != nil {
		log.Fatal(err)
	}
}
