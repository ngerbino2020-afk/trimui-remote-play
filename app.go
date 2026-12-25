package main

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"net/netip"
	"time"
)

type page int

const (
	home page = iota
	options
	test
	buttons
	address
	trust
	pairing
	searching
	choose
	playing
	problem
)

type result struct {
	d     *device
	hosts []host
	err   error
}
type app struct {
	screen      *screen
	board       *canvas
	config      prefs
	page        page
	selected    int
	d           *device
	hosts       []host
	ip          [4]byte
	pin, reason string
	temporary   bool
	cancel      context.CancelFunc
	done        chan result
	pinUpdate   chan string
	pipe        *pipeline
	visible     bool
	escape      escapeGesture
	rawMapping  bool
	holding     time.Time
	step        int
	draft       prefs
	mapStarted  time.Time
}

func (a *app) set(p page) {
	if p == buttons {
		a.rawMapping = a.screen != nil && a.screen.joy != 0
		a.mapStarted = time.Now()
	}
	a.page = p
	a.selected = 0
	a.pin = ""
	a.visible = false
	a.escape = escapeGesture{}
	a.holding = time.Time{}
}
func (a *app) fail(e error) { a.reason = e.Error(); a.set(problem) }
func (a *app) start(p page, f func(context.Context) result) {
	a.set(p)
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.done = make(chan result, 1)
	go func() { a.done <- f(ctx) }()
}

// One worker group at a time. Join it before reusing any UI state or closing SDL.
func (a *app) finish(cancelled bool) {
	if a.cancel == nil {
		return
	}
	op := a.page
	if cancelled {
		if a.pipe != nil {
			a.pipe.pause(true, true, time.Now())
		}
		a.cancel()
	}
	r := <-a.done
	a.cancel()
	a.cancel = nil
	a.done = nil
	a.pinUpdate = nil
	a.pin = ""
	if op == playing {
		a.screen.silence()
		a.screen.clearVideo()
		a.pipe = nil
	}
	if cancelled {
		r.d.forget()
		a.set(home)
		return
	}
	if r.err != nil {
		a.fail(r.err)
		return
	}
	switch op {
	case pairing:
		a.d.forget()
		a.d = r.d
		a.set(home)
	case searching:
		a.hosts = r.hosts
		a.set(choose)
	default:
		a.set(home)
	}
}
func (a *app) beginPair() {
	a.pinUpdate = make(chan string, 1)
	a.start(pairing, func(ctx context.Context) result {
		d, e := pair(ctx, stockNetwork(), func(pin string) { a.pinUpdate <- pin })
		return result{d: d, err: e}
	})
}
func (a *app) search() {
	a.start(searching, func(ctx context.Context) result {
		hosts, e := discover(ctx, stockNetwork(), a.d)
		return result{hosts: hosts, err: e}
	})
}

type quiet struct{}

func (quiet) play([]int16) {}
func (a *app) play(h host) {
	if a.config.Disabled {
		a.fail(errors.New("Enable OpenH264 in settings first"))
		return
	}
	p := newPipeline()
	a.pipe = p
	cfg := a.config
	a.start(playing, func(parent context.Context) result {
		dec, e := newNative()
		if e != nil {
			return result{err: e}
		}
		defer dec.close()
		prof := profiles[cfg.Profile]
		g, e := authorize(parent, stockNetwork(), a.d, h, prof)
		if e != nil {
			return result{err: e}
		}
		var sound soundSink = a.screen
		if cfg.Muted {
			sound = quiet{}
		}
		ctx, cancel := context.WithCancel(parent)
		join := p.workers(ctx, dec, sound)
		e = stream(ctx, stockNetwork(), g, a.d.user, prof, p)
		cancel()
		join()
		return result{err: e}
	})
}

var controlNames = []string{"A / Confirm", "B / Back", "X", "Y", "Select", "Menu", "Start", "L3", "R3", "L1", "R1", "Up", "Down", "Left", "Right"}

// Sticks may lack push buttons. Leave any unassigned indices for unused controls.
var order = []int{0, 1, 2, 3, 4, 6, 9, 10, 11, 12, 13, 14}

func (a *app) steps() []int {
	if a.rawMapping {
		return []int{0, 1, 2, 3, 4, 6, 9, 10, 11, 12, 13, 14, 7, 8, 5}
	}
	return order
}

func (a *app) mapButton(raw uint32) {
	order := a.steps()
	if a.step >= len(order) {
		a.set(home)
		return
	}
	if countPhysical(raw) != 1 {
		return
	}
	idx := bits.TrailingZeros32(raw)
	if a.rawMapping && a.step >= len(order)-3 && idx == a.draft.Buttons[0] {
		idx = -1
	}
	for _, slot := range order[:a.step] {
		if idx >= 0 && a.draft.Buttons[slot] == idx {
			return
		}
	}
	slot := order[a.step]
	for i, b := range a.draft.Buttons {
		if idx >= 0 && b == idx {
			a.draft.Buttons[i] = a.draft.Buttons[slot]
			break
		}
	}
	a.draft.Buttons[slot] = idx
	a.step++
	a.mapStarted = time.Now()
	if a.step == len(order) {
		a.draft.DigitalTriggers = a.rawMapping
		a.draft.RawMapped = a.rawMapping
		if !a.draft.valid() {
			a.fail(errors.New("Mapping invalid. Reset settings and retry."))
			return
		}
		a.config = a.draft
		a.temporary = !a.config.save()
		a.set(test)
	}
}
func (a *app) ui(p pad) view {
	v := view{badge: "Local session", footer: "D-pad   Navigate       A   Select       B   Back", pos: a.selected}
	prof := profiles[a.config.Profile]
	quality := fmt.Sprintf("%d x %d    /    30 fps    /    %d Mbps", prof.Width, prof.Height, prof.Kbps/1000)
	switch a.page {
	case home:
		v.heading = "Play from your PC"
		v.subtitle = "Pairing lasts until you close this app. Use a trusted home network."
		action := "Pair with Steam"
		v.badge = "Not paired"
		if a.d != nil {
			action = "Find a PC"
			v.badge = "Paired this session"
		}
		v.list = []string{action, "Check display, sound and controls", "Settings"}
		if a.d != nil {
			v.list = append(v.list, "Forget pairing on handheld")
		}
		v.list = append(v.list, "Exit to TrimUI")
		v.footer = "A   Select       B   Exit       " + quality
	case options:
		v.heading = "Settings"
		v.subtitle = "Use left or right to change a setting."
		if a.temporary {
			v.subtitle = "Card is read-only. Changes apply until exit."
		}
		sound := "On"
		codec := "On"
		if a.config.Muted {
			sound = "Off"
		}
		if a.config.Disabled {
			codec = "Off"
		}
		v.list = []string{"Video     " + quality, "Sound     " + sound, "OpenH264 Video Codec provided by Cisco Systems, Inc.     " + codec, "Map controller buttons", "Reset settings"}
		v.footer = "A   Change       B   Home       License details in the licenses folder"
	case test:
		v.check = true
		v.keys = p
		v.keys.buttons = a.config.menuButtons(p.buttons)
		v.heading = "Device check"
		v.badge = "Offline"
		v.subtitle = a.screen.controller() + "    /    Press buttons to see their mapping."
		v.footer = "A   Stereo tones      X   Test video surface      Y   Check codecs      B   Back"
		if a.screen.sound == 0 {
			v.subtitle += "    No audio device."
		}
		if a.reason != "" {
			v.subtitle = a.reason
		}
	case buttons:
		order := a.steps()
		if a.step >= len(order) {
			a.set(home)
			return a.ui(p)
		}
		key := controlNames[order[a.step]]
		if len(order) == 15 {
			switch order[a.step] {
			case 7:
				key = "L2"
			case 8:
				key = "R2"
			}
		}
		v.heading = "Map buttons"
		v.subtitle = "Press each physical control once. Use a different button for each step."
		v.list = []string{fmt.Sprintf("%d of %d     /     %s", a.step+1, len(order), key)}
		v.footer = "Wait 20 seconds to cancel. Changes are saved after the last button."
		if a.rawMapping && a.step >= len(order)-3 {
			v.subtitle = "Optional button. Tap the A button you mapped to skip."
		}
	case trust:
		v.heading = "Confirm your network"
		v.subtitle = "Use only a trusted home network. Steam media packets are not authenticated."
		v.list = []string{"Go back", "I trust this PC and network. Pair with Steam."}
		v.footer = "A   Select       B   Cancel       Steam can expose your desktop."
	case pairing:
		v.heading = "Pair with Steam"
		v.pin = a.pin
		v.subtitle = "Contacting Steam securely..."
		v.footer = "B   Cancel       Keep the PIN private"
		if v.pin != "" {
			v.subtitle = "Enter this PIN in Steam on your PC. Never enter your password here."
		}
	case searching:
		v.heading = "Looking for Steam"
		v.subtitle = "Searching your home network..."
		v.footer = "B   Cancel"
	case choose:
		v.heading = "Choose your PC"
		v.subtitle = "Confirm the address before connecting. Remote Play may show your desktop."
		if len(a.hosts) == 0 {
			v.subtitle = "No PCs found. Check Remote Play or enter a private IPv4 address."
		}
		for _, h := range a.hosts {
			v.list = append(v.list, h.name+"       "+h.ip.String())
		}
		v.list = append(v.list, "Enter address manually", "Search again")
	case address:
		v.heading = "PC address"
		v.subtitle = "Left or right selects a number. Up or down changes it."
		row := ""
		for i, x := range a.ip {
			if i == a.selected {
				row += fmt.Sprintf("  [ %03d ]  ", x)
			} else {
				row += fmt.Sprintf("    %03d    ", x)
			}
		}
		v.list = []string{row}
		v.pos = 0
		v.footer = "A   Connect       B   Cancel       Private IPv4 only"
	case playing:
		v.heading = "Connecting"
		v.subtitle = "Check Steam on the PC for an approval prompt."
		if a.pipe.connected.Load() {
			v.subtitle = "Waiting for the first picture..."
		}
		if a.pipe.locked.Load() {
			v.heading = "Unlock the PC"
			v.subtitle = "Steam cannot display the lock screen or a security prompt."
		}
		if !a.holding.IsZero() {
			v.heading = "Disconnecting"
			v.subtitle = "Keep holding both buttons to leave the stream."
			v.progress = int(time.Since(a.holding) / time.Millisecond)
		}
		v.footer = "Hold Select + Start or four buttons to exit. B cancels while connecting."
	case problem:
		v.heading = "Remote Play"
		v.subtitle = a.reason
		v.list = []string{"Return home"}
		v.footer = "A or B   Home"
	}
	return v
}

// On the stock Smart Pro layout, the right physical button (A) is
// reported in SDL's east/B slot. Only translate local menu events.
// A manual layout and the pad sampled for a live game are untouched.
func (p prefs) menuButtons(keys uint16) uint16 {
	if p.RawMapped || p.Buttons[0] != 0 || p.Buttons[1] != 1 {
		return keys
	}
	return keys&^(okButton|back) | (keys&okButton)<<1 | (keys&back)>>1
}

func (a *app) action(pressed uint16, raw uint32) bool {
	if a.page == buttons {
		a.mapButton(raw)
		return false
	}
	if pressed&back != 0 {
		if a.page == home {
			return true
		}
		if a.cancel != nil {
			a.finish(true)
		} else {
			a.screen.silence()
			a.set(home)
		}
		return false
	}
	if a.page == address {
		switch {
		case pressed&left != 0:
			a.selected = (a.selected + 3) % 4
		case pressed&right != 0:
			a.selected = (a.selected + 1) % 4
		case pressed&up != 0:
			a.ip[a.selected]++
		case pressed&down != 0:
			a.ip[a.selected]--
		case pressed&okButton != 0:
			ip := netip.AddrFrom4(a.ip)
			if !lanIP(ip) {
				a.fail(errors.New("Choose a private IPv4 host address"))
			} else {
				a.play(host{"Manual PC", ip})
			}
		}
		return false
	}
	if a.page == test {
		if pressed&4 != 0 {
			if a.screen.present(testPattern()) {
				time.Sleep(1100 * time.Millisecond)
				a.reason = "Video surface ready. Check that the bars were in color."
			} else {
				a.reason = "This SDL renderer cannot display IYUV video."
			}
			a.screen.clearVideo()
		}
		if pressed&okButton != 0 {
			a.screen.silence()
			a.screen.play(stereoTest())
		}
		if pressed&8 != 0 {
			if a.config.Disabled {
				a.reason = "OpenH264 is disabled."
			} else if c, e := newNative(); e != nil {
				a.reason = e.Error()
			} else {
				a.reason = codecCheck(c, func(f *frame) bool {
					if !a.screen.present(f) {
						return false
					}
					time.Sleep(500 * time.Millisecond)
					return true
				})
				c.close()
				a.screen.clearVideo()
			}
		}
		return false
	}
	if pressed&(up|down) != 0 {
		n := len(a.ui(pad{}).list)
		if n > 0 {
			step := 1
			if pressed&up != 0 {
				step = -1
			}
			a.selected = (a.selected + n + step) % n
		}
		return false
	}
	if a.page == options && pressed&(okButton|right|left) != 0 {
		switch a.selected {
		case 0:
			delta := 1
			if pressed&left != 0 {
				delta = -1
			}
			a.config.Profile = (a.config.Profile + delta + len(profiles)) % len(profiles)
		case 1:
			a.config.Muted = !a.config.Muted
		case 2:
			a.config.Disabled = !a.config.Disabled
		case 3:
			if pressed&okButton != 0 {
				a.draft = a.config
				if a.screen.joy == 0 {
					a.draft.Buttons = defaults().Buttons
				}
				a.step = 0
				a.set(buttons)
			}
			return false
		case 4:
			if pressed&okButton == 0 {
				return false
			}
			a.config = defaults()
		}
		a.temporary = !a.config.save()
		return false
	}
	if pressed&okButton == 0 {
		return false
	}
	switch a.page {
	case trust:
		if a.selected == 1 {
			a.beginPair()
		} else {
			a.set(home)
		}
	case home:
		switch a.selected {
		case 0:
			if a.d == nil {
				a.set(trust)
			} else {
				a.search()
			}
		case 1:
			a.reason = ""
			a.set(test)
		case 2:
			a.set(options)
		case 3:
			if a.d != nil {
				a.d.forget()
				a.d = nil
				a.set(home)
			} else {
				return true
			}
		case 4:
			return true
		}
	case choose:
		if a.selected < len(a.hosts) {
			a.play(a.hosts[a.selected])
		} else if a.selected == len(a.hosts) {
			a.set(address)
		} else {
			a.search()
		}
	case problem:
		a.set(home)
	}
	return false
}
func run(s *screen) {
	a := &app{screen: s, board: artwork(), config: readPrefs(), ip: [4]byte{192, 168, 1, 2}}
	defer func() { a.finish(true); a.d.forget() }()
	var prev uint16
	var prevRaw uint32
	released := false
	var paint, repeat time.Time
	// Hold three physical buttons at home to remap an unknown joystick.
	var combo time.Time
	for {
		raw, quit := s.sample()
		if quit {
			return
		}
		p := a.config.apply(raw)
		if !released {
			if raw.physical() == 0 {
				released = true
			}
			p = pad{}
			raw = pad{}
		}
		if a.page == buttons && time.Since(a.mapStarted) > 20*time.Second {
			a.set(home)
		}
		edge := p.buttons &^ prev
		rawEdge := raw.physical() &^ prevRaw
		prev = p.buttons
		prevRaw = raw.physical()
		if a.page != playing && p.axes[1] > 20000 {
			p.buttons |= down
		} else if a.page != playing && p.axes[1] < -20000 {
			p.buttons |= up
		}
		if a.page != playing && a.page != buttons && p.buttons&(up|down) != 0 {
			if repeat.IsZero() {
				repeat = time.Now().Add(340 * time.Millisecond)
				if edge == 0 {
					edge = p.buttons & (up | down)
				}
			} else if time.Now().After(repeat) {
				edge = p.buttons & (up | down)
				repeat = time.Now().Add(85 * time.Millisecond)
			}
		} else {
			repeat = time.Time{}
		}
		if a.page == home && countPhysical(raw.physical()) >= 3 {
			if combo.IsZero() {
				combo = time.Now()
			}
			if time.Since(combo) > 2*time.Second {
				a.draft = a.config
				if a.screen.joy == 0 {
					a.draft.Buttons = defaults().Buttons
				}
				a.step = 0
				a.set(buttons)
			}
			edge = 0
			rawEdge = 0
		} else {
			combo = time.Time{}
		}
		if a.cancel != nil && len(a.done) > 0 {
			a.finish(false)
			edge = 0
			paint = time.Time{}
		}
		select {
		case pin := <-a.pinUpdate:
			a.pin = pin
			paint = time.Time{}
		default:
		}
		if a.page == playing || a.page == buttons {
			gp, held := a.escape.filter(p, raw.physical(), time.Now())
			if held {
				if a.holding.IsZero() {
					a.holding = time.Now()
				}
				if time.Since(a.holding) > 1200*time.Millisecond {
					if a.cancel != nil {
						a.finish(true)
					} else {
						a.set(home)
					}
					paint = time.Time{}
					continue
				}
			} else {
				a.holding = time.Time{}
			}
			if a.page == playing {
				wasVisible := a.visible
				a.pipe.pause(!s.focused || held || a.escape.blocked, s.interrupted, time.Now())
				if wasVisible || held || a.escape.blocked {
					edge = 0
				}
				if pic := a.pipe.picture.Swap(nil); pic != nil {
					gen, ok := a.pipe.current()
					if ok && gen == pic.generation && time.Since(pic.created) <= frameTimeout {
						if !s.present(pic) {
							a.finish(true)
							a.fail(errors.New("Video texture unavailable"))
							paint = time.Time{}
							continue
						}
						a.pipe.presented(pic, time.Now())
					}
				}
				if _, armed := a.pipe.controls(time.Now()); !armed && !neutral(p) {
					gp = p
				}
				a.visible = a.pipe.sample(gp, time.Now())
				if wasVisible && !a.visible {
					paint = time.Time{}
					s.clearVideo()
				}
				if z := a.pipe.rumble.Swap(nil); z != nil && a.visible && s.gc != 0 && s.GameControllerRumble != nil {
					s.GameControllerRumble(s.gc, z.low, z.high, z.duration)
				}
				if a.visible {
					time.Sleep(2 * time.Millisecond)
					continue
				}
			}
		}
		if edge != 0 || rawEdge != 0 {
			if a.action(a.config.menuButtons(edge), rawEdge) {
				return
			}
			paint = time.Time{}
		}
		if time.Now().After(paint) {
			s.show(a.board.render(a.ui(p)))
			paint = time.Now().Add(100 * time.Millisecond)
		}
		time.Sleep(8 * time.Millisecond)
	}
}
