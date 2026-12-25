package main

import (
	"fmt"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
)

const (
	okButton  uint16 = 1 << 0
	back      uint16 = 1 << 1
	selectKey uint16 = 1 << 4
	startKey  uint16 = 1 << 6
	up        uint16 = 1 << 11
	down      uint16 = 1 << 12
	left      uint16 = 1 << 13
	right     uint16 = 1 << 14
	chord            = startKey | selectKey
)

func fit(w, h int) (int, int) {
	if w*720 > 1280*h {
		return 1280, h * 1280 / w
	}
	return w * 720 / h, 720
}
func stereoTest() []int16 {
	pcm := make([]int16, 48000*2)
	for i := 0; i < 48000; i++ {
		j := i % 24000
		if j < 16000 {
			amp := float64(min(j, 16000-j, 800)) * 5
			pcm[i*2+i/24000] = int16(amp * math.Sin(2*math.Pi*float64(440+220*(i/24000))*float64(j)/48000))
		}
	}
	return pcm
}

type view struct {
	heading, subtitle, badge, footer, pin string
	list                                  []string
	pos                                   int
	check                                 bool
	keys                                  pad
	progress                              int
}

var (
	navy  = color.RGBA{9, 21, 34, 255}
	panel = color.RGBA{20, 42, 61, 255}
	sea   = color.RGBA{87, 234, 192, 255}
	white = color.RGBA{240, 248, 255, 255}
	muted = color.RGBA{160, 188, 207, 255}
	amber = color.RGBA{255, 198, 114, 255}
)

type canvas struct {
	*image.RGBA
	faces map[int]font.Face
}

func artwork() *canvas {
	return &canvas{image.NewRGBA(image.Rect(0, 0, 1280, 720)), make(map[int]font.Face)}
}
func (c *canvas) box(x, y, w, h int, col color.RGBA) {
	draw.Draw(c, image.Rect(x, y, x+w, y+h), image.NewUniform(col), image.Point{}, draw.Src)
}
func (c *canvas) text(x, y, size int, col color.RGBA, str string) {
	f := c.faces[size]
	if f == nil {
		raw := goregular.TTF
		if size < 0 {
			raw = gobold.TTF
		}
		tf, _ := opentype.Parse(raw)
		f, _ = opentype.NewFace(tf, &opentype.FaceOptions{Size: math.Abs(float64(size)), DPI: 72, Hinting: font.HintingFull})
		c.faces[size] = f
	}
	d := font.Drawer{Dst: c.RGBA, Src: image.NewUniform(col), Face: f, Dot: fixed.P(x, y)}
	for len(str) > 1 && d.MeasureString(str).Ceil() > 1220-x {
		str = str[:len(str)-1]
	}
	d.DrawString(str)
}
func (c *canvas) render(v view) *image.RGBA {
	c.box(0, 0, 1280, 720, navy)
	c.box(60, 40, 45, 32, sea)
	c.box(65, 45, 35, 22, navy)
	c.box(73, 77, 19, 4, sea)
	c.text(124, 72, -27, white, "REMOTE PLAY")
	c.text(897, 72, -22, sea, strings.ToUpper(v.badge))
	c.box(60, 104, 1160, 2, panel)
	c.text(60, 175, -52, white, v.heading)
	c.text(62, 221, 28, muted, v.subtitle)
	if v.pin != "" {
		for i, r := range v.pin {
			x := 168 + 244*i
			c.box(x, 270, 207, 244, panel)
			c.text(x+54, 450, -160, sea, string(r))
		}
		c.text(241, 580, 32, white, "Steam  /  Settings  /  Remote Play  /  Pair Steam Link")
	} else if v.check {
		for i, b := range []color.RGBA{white, amber, sea, {40, 162, 227, 255}, {218, 83, 141, 255}, {205, 46, 46, 255}, {43, 50, 179, 255}, {0, 0, 0, 255}} {
			c.box(60+i*145, 256, 145, 84, b)
		}
		for i, name := range []string{"A", "B", "X", "Y", "Select", "Menu", "Start", "L3", "R3", "L1", "R1", "Up", "Down", "Left", "Right", "15"} {
			x := 60 + 145*(i%8)
			y := 365 + 78*(i/8)
			fill, ink := panel, white
			if v.keys.buttons&(1<<i) != 0 {
				fill, ink = sea, navy
			}
			c.box(x, y, 135, 67, fill)
			c.text(x+20, y+45, -26, ink, name)
		}
		c.text(60, 566, 26, muted, fmt.Sprintf("Sticks    %d, %d      /      %d, %d           Triggers    %d, %d", v.keys.axes[0], v.keys.axes[1], v.keys.axes[2], v.keys.axes[3], v.keys.axes[4], v.keys.axes[5]))
	} else {
		top := max(0, v.pos-4)
		for i := top; i < min(top+5, len(v.list)); i++ {
			x, y := 60, 253+(i-top)*74
			bg, ink := panel, white
			if i == v.pos {
				bg, ink = sea, navy
			}
			c.box(x, y, 1160, 64, bg)
			c.text(x+22, y+43, -29, ink, v.list[i])
		}
	}
	if v.progress > 0 {
		c.box(60, 613, min(1160, v.progress*1160/1200), 6, amber)
	}
	c.box(60, 633, 1160, 2, panel)
	c.text(60, 683, 26, muted, v.footer)
	return c.RGBA
}
