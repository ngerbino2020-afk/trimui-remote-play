package main

import (
	"errors"
	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
	"image"
	"os"
	"reflect"
	"runtime"
	"time"
	"unsafe"
)

type rect struct{ X, Y, W, H int32 }
type spec struct {
	hz                 int32
	format             uint16
	channels, silence  byte
	samples, pad       uint16
	size               uint32
	callback, userdata uintptr
}
type api struct {
	Init                      func(uint32) int32
	Quit                      func()
	CreateWindow              func(string, int32, int32, int32, int32, uint32) uintptr
	DestroyWindow             func(uintptr)
	CreateRenderer            func(uintptr, int32, uint32) uintptr
	DestroyRenderer           func(uintptr)
	RenderSetLogicalSize      func(uintptr, int32, int32) int32
	SetRenderDrawColor        func(uintptr, byte, byte, byte, byte) int32
	RenderClear               func(uintptr) int32
	RenderCopy                func(uintptr, uintptr, *rect, *rect) int32
	RenderPresent             func(uintptr)
	CreateTexture             func(uintptr, uint32, int32, int32, int32) uintptr
	DestroyTexture            func(uintptr)
	UpdateTexture             func(uintptr, *rect, *byte, int32) int32
	UpdateYUVTexture          func(uintptr, *rect, *byte, int32, *byte, int32, *byte, int32) int32
	SetHint                   func(string, string) int32
	PollEvent                 func(*[8]uint64) int32
	ShowCursor                func(int32) int32
	GetKeyboardState          func(*int32) unsafe.Pointer
	NumJoysticks              func() int32
	IsGameController          func(int32) int32
	GameControllerOpen        func(int32) uintptr
	GameControllerClose       func(uintptr)
	GameControllerGetButton   func(uintptr, int32) byte
	GameControllerGetAxis     func(uintptr, int32) int16
	GameControllerGetAttached func(uintptr) int32
	GameControllerRumble      func(uintptr, uint16, uint16, uint32) int32
	JoystickOpen              func(int32) uintptr
	JoystickClose             func(uintptr)
	JoystickGetAttached       func(uintptr) int32
	JoystickGetButton         func(uintptr, int32) byte
	JoystickGetAxis           func(uintptr, int32) int16
	JoystickNumHats           func(uintptr) int32
	JoystickGetHat            func(uintptr, int32) byte
	OpenAudioDevice           func(uintptr, int32, *spec, *spec, int32) uint32
	CloseAudioDevice          func(uint32)
	PauseAudioDevice          func(uint32, int32)
	QueueAudio                func(uint32, *int16, uint32) int32
	ClearQueuedAudio          func(uint32)
	GetQueuedAudioSize        func(uint32) uint32
}
type screen struct {
	interrupted bool
	slept       time.Duration
	haveBoot    bool
	api
	handle, win, renderer, ui, yuv, gc, joy uintptr
	vw, vh                                  int
	sound                                   uint32
	started                                 bool
	focused                                 bool
	nextScan                                time.Time
}

func openScreen() (*screen, error) {
	s := &screen{focused: true}
	var e error
	for _, lib := range []string{"/usr/trimui/lib/libSDL2-2.0.so.0", "/usr/trimui/lib/libSDL2.so"} {
		s.handle, e = purego.Dlopen(lib, purego.RTLD_LOCAL|purego.RTLD_NOW)
		if e == nil {
			break
		}
	}
	if e != nil {
		return nil, errors.New("SDL2 unavailable")
	}
	bind := reflect.ValueOf(&s.api).Elem()
	for i := 0; i < bind.NumField(); i++ {
		name := bind.Type().Field(i).Name
		addr, e := purego.Dlsym(s.handle, "SDL_"+name)
		if e != nil {
			if name == "GameControllerRumble" {
				continue
			}
			return nil, errors.New("SDL2 symbol unavailable")
		}
		purego.RegisterFunc(bind.Field(i).Addr().Interface(), addr)
	}
	s.SetHint("SDL_RENDER_SCALE_QUALITY", "1")
	if s.Init(0x20|0x200|0x2000) != 0 {
		return nil, errors.New("Display init failed")
	}
	s.win = s.CreateWindow("Remote Play", 0, 0, 1280, 720, 0x1001)
	if s.win == 0 {
		return nil, errors.New("Window failed")
	}
	s.renderer = s.CreateRenderer(s.win, -1, 6)
	if s.renderer == 0 {
		s.renderer = s.CreateRenderer(s.win, -1, 0)
	}
	if s.renderer == 0 {
		return nil, errors.New("Renderer failed")
	}
	s.ShowCursor(0)
	s.RenderSetLogicalSize(s.renderer, 1280, 720)
	s.SetRenderDrawColor(s.renderer, 0, 0, 0, 255)
	s.ui = s.CreateTexture(s.renderer, 0x16762004, 1, 1280, 720)
	if s.ui == 0 {
		return nil, errors.New("RGBA texture unavailable")
	}
	if s.Init(0x10) == 0 {
		want := spec{hz: 48000, format: 0x8010, channels: 2, samples: 512}
		var got spec
		s.sound = s.OpenAudioDevice(0, 0, &want, &got, 0)
	}
	return s, nil
}
func (s *screen) releasePad() {
	if s.gc != 0 {
		s.GameControllerClose(s.gc)
		s.gc = 0
	}
	if s.joy != 0 {
		s.JoystickClose(s.joy)
		s.joy = 0
	}
}
func (s *screen) close() {
	s.releasePad()
	if s.sound != 0 {
		s.CloseAudioDevice(s.sound)
	}
	s.clearVideo()
	s.DestroyTexture(s.ui)
	s.DestroyRenderer(s.renderer)
	s.DestroyWindow(s.win)
	s.Quit()
	purego.Dlclose(s.handle)
}
func (s *screen) clearVideo() {
	if s.yuv != 0 {
		s.DestroyTexture(s.yuv)
		s.yuv = 0
	}
}
func (s *screen) show(img *image.RGBA) {
	s.UpdateTexture(s.ui, nil, &img.Pix[0], int32(img.Stride))
	s.RenderClear(s.renderer)
	s.RenderCopy(s.renderer, s.ui, nil, nil)
	s.RenderPresent(s.renderer)
}
func (s *screen) present(p *frame) bool {
	if s.yuv == 0 || s.vw != p.w || s.vh != p.h {
		s.clearVideo()
		s.vw = p.w
		s.vh = p.h
		s.yuv = s.CreateTexture(s.renderer, 0x56555949, 1, int32(p.w), int32(p.h))
	}
	w := int32(p.w)
	if s.yuv == 0 || s.UpdateYUVTexture(s.yuv, nil, &p.planes[0][0], w, &p.planes[1][0], w/2, &p.planes[2][0], w/2) != 0 {
		return false
	}
	x, y := fit(p.w, p.h)
	dst := rect{int32(1280-x) / 2, int32(720-y) / 2, int32(x), int32(y)}
	s.RenderClear(s.renderer)
	if s.RenderCopy(s.renderer, s.yuv, nil, &dst) != 0 {
		return false
	}
	s.RenderPresent(s.renderer)
	return true
}
func (s *screen) play(samples []int16) {
	if s.sound == 0 || len(samples) == 0 {
		return
	}
	if s.GetQueuedAudioSize(s.sound) > 24000 {
		return
	}
	s.QueueAudio(s.sound, &samples[0], uint32(2*len(samples)))
	if !s.started && s.GetQueuedAudioSize(s.sound) >= 7680 {
		s.PauseAudioDevice(s.sound, 0)
		s.started = true
	}
}
func (s *screen) silence() {
	if s.sound != 0 {
		s.PauseAudioDevice(s.sound, 1)
		s.ClearQueuedAudio(s.sound)
		s.started = false
	}
}
func (s *screen) controller() string {
	if s.gc != 0 {
		return "SDL controller"
	}
	if s.joy != 0 {
		return "Raw joystick"
	}
	return "Keyboard / no pad"
}
func (s *screen) sample() (pad, bool) {
	s.interrupted = false
	// CLOCK_MONOTONIC excludes suspend, CLOCK_BOOTTIME includes it.
	var boot, mono unix.Timespec
	if unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) == nil && unix.ClockGettime(unix.CLOCK_MONOTONIC, &mono) == nil {
		delta := time.Duration(boot.Nano() - mono.Nano())
		s.interrupted = s.haveBoot && delta-s.slept > 100*time.Millisecond
		s.haveBoot = true
		s.slept = delta
	}
	var ev [8]uint64
	for s.PollEvent(&ev) != 0 {
		kind := uint32(ev[0])
		switch kind {
		case 0x103, 0x104:
			s.interrupted = true
			s.focused = false
		case 0x106:
			s.interrupted = true
			s.focused = true
		}
		if kind == 0x100 {
			return pad{}, true
		}
		if kind == 0x200 {
			switch byte(ev[1] >> 32) {
			case 1, 9, 12:
				s.focused = true
			case 2, 7, 13:
				s.interrupted = true
				s.focused = false
			case 14:
				return pad{}, true
			}
		}
	}
	if s.gc != 0 && s.GameControllerGetAttached(s.gc) == 0 || s.joy != 0 && s.JoystickGetAttached(s.joy) == 0 {
		s.interrupted = true
		s.releasePad()
	}
	if s.gc == 0 && s.joy == 0 && time.Now().After(s.nextScan) {
		s.nextScan = time.Now().Add(time.Second)
		for i := int32(0); i < s.NumJoysticks(); i++ {
			if s.IsGameController(i) != 0 {
				s.gc = s.GameControllerOpen(i)
			}
			if s.gc == 0 {
				s.joy = s.JoystickOpen(i)
			}
			if s.gc != 0 || s.joy != 0 {
				break
			}
		}
	}
	var p pad
	if !s.focused {
		return p, false
	}
	if s.gc != 0 {
		for i := int32(0); i < 15; i++ {
			if s.GameControllerGetButton(s.gc, i) != 0 {
				p.buttons |= 1 << i
			}
		}
		for i := range p.axes {
			p.axes[i] = s.GameControllerGetAxis(s.gc, int32(i))
		}
	} else if s.joy != 0 {
		for i := int32(0); i < 16; i++ {
			if s.JoystickGetButton(s.joy, i) != 0 {
				p.buttons |= 1 << i
			}
		}
		if s.JoystickNumHats(s.joy) > 0 {
			p.applyHat(s.JoystickGetHat(s.joy, 0))
		}
		for i := range p.axes {
			p.axes[i] = s.JoystickGetAxis(s.joy, int32(i))
		}
	}
	var count int32
	k := s.GetKeyboardState(&count)
	if k != nil && count >= 83 {
		keys := unsafe.Slice((*byte)(k), int(count))
		for i, key := range []int{29, 27, 4, 22, 42, 41, 40, 0, 0, 20, 26, 82, 81, 80, 79} {
			if key != 0 && keys[key] != 0 {
				p.buttons |= 1 << i
			}
		}
		if keys[41] != 0 {
			p.buttons |= back
		}
	}
	return p, false
}
func main() {
	runtime.LockOSThread()
	if len(os.Args) == 2 && (os.Args[1] == "--codec-worker" || os.Args[1] == "--codec-worker-ram") {
		codecWorker(os.Args[1] == "--codec-worker-ram")
		return
	}
	s, err := openScreen()
	if err != nil {
		switch err.Error() {
		case "Display init failed", "Window failed":
			os.Exit(21)
		case "Renderer failed", "RGBA texture unavailable":
			os.Exit(22)
		default:
			os.Exit(20)
		}
	}
	defer s.close()
	run(s)
}
