package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"
)

// The icons are drawn here, in code, from one design: a pulse line on a
// rounded square, like a ping graph. Every size and state comes from the same
// shapes, so there are no image files to keep in step. The tray icon changes
// shape as well as colour, so it reads without relying on colour alone:
//
//   up        green,  a normal pulse
//   degraded  amber,  a jagged pulse
//   down      red,    a flat line
//   stopped   grey,   a dotted line (service stopped, or no data)
//   app       blue,   a normal pulse (the program's own icon)
//
// `droptrace icon --out FILE.ico` writes the app icon for the
// installer, and `icon --svg` prints the design as SVG.

type iconState int

const (
	iconApp iconState = iota
	iconUp
	iconDegraded
	iconDown
	iconStopped
)

var iconColors = map[iconState]color.RGBA{
	iconApp:      {0x25, 0x7d, 0xe0, 0xff},
	iconUp:       {0x16, 0x9c, 0x4c, 0xff},
	iconDegraded: {0xd9, 0x77, 0x06, 0xff},
	iconDown:     {0xdc, 0x26, 0x26, 0xff},
	iconStopped:  {0x6b, 0x72, 0x80, 0xff},
}

type pt struct{ x, y float64 }

// The shapes, on a 32 x 32 grid.
var (
	pulseNormal = []pt{{5, 18}, {10, 18}, {13, 10}, {18, 24}, {21, 18}, {27, 18}}
	pulseJagged = []pt{{5, 17}, {8.5, 17}, {11.5, 12.5}, {15.5, 21.5}, {19.5, 12.5}, {22.5, 17}, {27, 17}}
	pulseFlat   = []pt{{5, 16.5}, {27, 16.5}}
	pulseDots   = []pt{{6.5, 16.5}, {12.75, 16.5}, {19.25, 16.5}, {25.5, 16.5}}
)

func iconShape(s iconState) (line []pt, dots []pt) {
	switch s {
	case iconDegraded:
		return pulseJagged, nil
	case iconDown:
		return pulseFlat, nil
	case iconStopped:
		return nil, pulseDots
	}
	return pulseNormal, nil
}

// renderIcon draws one icon at size x size pixels, anti-aliased by sampling
// each pixel 5 x 5 times.
func renderIcon(s iconState, size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := iconColors[s]
	line, dots := iconShape(s)
	scale := float64(size) / 32
	stroke := 2.6
	if size <= 20 {
		stroke = 3.6 // thicker at tray size, so the line stays visible
	} else if size <= 32 {
		stroke = 3.0
	}
	dotR := stroke * 0.75
	const ss = 5
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var bgCov, fgCov float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/ss) / scale
					y := (float64(py) + (float64(sy)+0.5)/ss) / scale
					if !inRoundRect(x, y, 1, 1, 31, 31, 7) {
						continue
					}
					bgCov++
					if onLine(x, y, line, stroke/2) || onDots(x, y, dots, dotR) {
						fgCov++
					}
				}
			}
			n := float64(ss * ss)
			bgA, fgA := bgCov/n, fgCov/n
			if bgA == 0 {
				continue
			}
			// White line over the coloured square; the square's edge is the only
			// transparent part.
			r := float64(bg.R)*(bgA-fgA) + 255*fgA
			g := float64(bg.G)*(bgA-fgA) + 255*fgA
			b := float64(bg.B)*(bgA-fgA) + 255*fgA
			img.SetRGBA(px, py, color.RGBA{uint8(math.Round(r)), uint8(math.Round(g)), uint8(math.Round(b)), uint8(math.Round(bgA * 255))})
		}
	}
	return img
}

func inRoundRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx := math.Max(x0+r, math.Min(x, x1-r))
	cy := math.Max(y0+r, math.Min(y, y1-r))
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
}

func onLine(x, y float64, pts []pt, half float64) bool {
	for i := 0; i+1 < len(pts); i++ {
		if distToSeg(x, y, pts[i], pts[i+1]) <= half {
			return true
		}
	}
	return false
}

func onDots(x, y float64, dots []pt, r float64) bool {
	for _, d := range dots {
		if (x-d.x)*(x-d.x)+(y-d.y)*(y-d.y) <= r*r {
			return true
		}
	}
	return false
}

func distToSeg(x, y float64, a, b pt) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = math.Max(0, math.Min(1, ((x-a.x)*dx+(y-a.y)*dy)/l))
	}
	px, py := a.x+t*dx-x, a.y+t*dy-y
	return math.Sqrt(px*px + py*py)
}

func iconPNG(s iconState, size int) []byte {
	var b bytes.Buffer
	png.Encode(&b, renderIcon(s, size))
	return b.Bytes()
}

// iconICO packs PNG images of several sizes into one .ico file (Windows
// Vista and later read PNG entries).
func iconICO(s iconState, sizes []int) []byte {
	var imgs [][]byte
	for _, sz := range sizes {
		imgs = append(imgs, iconPNG(s, sz))
	}
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))}) // #nosec G115 -- a handful of icon sizes
	off := 6 + 16*len(sizes)
	for i, sz := range sizes {
		w := byte(sz) // #nosec G115 -- sizes up to 256, where 256 is written as 0 by the ICO format
		if sz >= 256 {
			w = 0
		}
		b.Write([]byte{w, w, 0, 0})
		binary.Write(&b, binary.LittleEndian, [2]uint16{1, 32})
		binary.Write(&b, binary.LittleEndian, [2]uint32{uint32(len(imgs[i])), uint32(off)}) // #nosec G115 -- small PNGs
		off += len(imgs[i])
	}
	for _, im := range imgs {
		b.Write(im)
	}
	return b.Bytes()
}

var icoSizes = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}

// iconSVG is the design as SVG, for the README and anyone redrawing it.
func iconSVG(s iconState) string {
	c := iconColors[s]
	line, dots := iconShape(s)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect x="1" y="1" width="30" height="30" rx="7" fill="#%02x%02x%02x"/>`, c.R, c.G, c.B)
	if len(line) > 0 {
		b.WriteString(`<polyline fill="none" stroke="#fff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" points="`)
		for i, p := range line {
			if i > 0 {
				b.WriteString(" ")
			}
			fmt.Fprintf(&b, "%g,%g", p.x, p.y)
		}
		b.WriteString(`"/>`)
	}
	for _, d := range dots {
		fmt.Fprintf(&b, `<circle cx="%g" cy="%g" r="1.95" fill="#fff"/>`, d.x, d.y)
	}
	b.WriteString("</svg>\n")
	return b.String()
}

// cmdIcon writes the icon files (used by the build).
func cmdIcon(_ string, opts []string) int {
	if len(opts) == 2 && opts[0] == "--out" {
		if err := os.WriteFile(opts[1], iconICO(iconApp, icoSizes), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(opts) >= 1 && opts[0] == "--svg" {
		st := map[string]iconState{"app": iconApp, "up": iconUp, "degraded": iconDegraded, "down": iconDown, "stopped": iconStopped}
		name := "app"
		if len(opts) > 1 {
			name = opts[1]
		}
		fmt.Print(iconSVG(st[name]))
		return 0
	}
	if len(opts) == 2 && opts[0] == "--png-dir" {
		for name, s := range map[string]iconState{"app": iconApp, "up": iconUp, "degraded": iconDegraded, "down": iconDown, "stopped": iconStopped} {
			for _, sz := range []int{16, 32, 64, 128} {
				os.WriteFile(fmt.Sprintf("%s/%s-%d.png", opts[1], name, sz), iconPNG(s, sz), 0o644)
			}
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "usage: icon --out FILE.ico | --svg [app|up|degraded|down|stopped] | --png-dir DIR")
	return 1
}
