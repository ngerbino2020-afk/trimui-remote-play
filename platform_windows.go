// Windows provides a rendering harness only. No network session or controller.
package main

import (
	"errors"
	"image"
	"image/png"
	"os"
)

type screen struct {
	samples              []pad
	paints               int
	interrupted          bool
	sound                uint32
	focused              bool
	gc, joy              uintptr
	GameControllerRumble func(uintptr, uint16, uint16, uint32) int32
}

func (s *screen) sample() (pad, bool) {
	if len(s.samples) == 0 {
		return pad{}, true
	}
	p := s.samples[0]
	s.samples = s.samples[1:]
	return p, false
}
func (s *screen) show(*image.RGBA)  { s.paints++ }
func (*screen) present(*frame) bool { return true }
func (*screen) controller() string  { return "Demo controller" }
func (*screen) clearVideo()         {}
func (*screen) play([]int16)        {}
func (*screen) silence()            {}
func newNative() (codecs, error)    { return nil, errors.New("Decoder test requires the handheld") }
func main() {
	a := app{screen: &screen{sound: 1}, config: defaults(), board: artwork()}
	for name, state := range map[string]page{"home": home, "settings": options, "check": test, "hosts": choose} {
		a.set(state)
		f, e := os.Create(name + ".png")
		if e != nil {
			panic(e)
		}
		if e = png.Encode(f, a.board.render(a.ui(pad{buttons: 1 << 3}))); e != nil {
			panic(e)
		}
		f.Close()
	}
	icon := image.NewRGBA(image.Rect(0, 0, 192, 192))
	c := canvas{RGBA: icon}
	c.box(6, 6, 180, 180, navy)
	c.box(24, 40, 144, 96, sea)
	c.box(33, 49, 126, 78, panel)
	c.box(67, 144, 58, 9, sea)
	for i := 0; i < 38; i++ {
		c.box(80+i, 65+i*3/5, 1, 46-i*6/5, white)
	}
	f, e := os.Create("icon.png")
	if e != nil {
		panic(e)
	}
	defer f.Close()
	if e = png.Encode(f, icon); e != nil {
		panic(e)
	}
}
