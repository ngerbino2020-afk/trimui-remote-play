package main

import "image/color"

// Check the exact three-plane format used by the streaming texture.
func testPattern() *frame {
	p := &frame{w: 640, h: 360}
	bars := []color.RGBA{white, amber, sea, {40, 162, 227, 255}, {218, 83, 141, 255}, {205, 46, 46, 255}, {43, 50, 179, 255}, {0, 0, 0, 255}}
	for i := range p.planes {
		width, height := p.w, p.h
		if i > 0 {
			width /= 2
			height /= 2
		}
		b := make([]byte, width*height)
		for x := 0; x < width; x++ {
			c := bars[x*len(bars)/width]
			y, u, v := color.RGBToYCbCr(c.R, c.G, c.B)
			b[x] = [3]byte{y, u, v}[i]
		}
		for row := 1; row < height; row++ {
			copy(b[row*width:], b[:width])
		}
		p.planes[i] = b
	}
	return p
}
