package main

import (
	"encoding/json"
	"io"
	"math/bits"
	"os"
	"path/filepath"
)

type prefs struct {
	Version         int
	RawMapped       bool
	Profile         int
	Muted, Disabled bool
	DigitalTriggers bool
	Buttons         [15]int
	Axes            [6]int
}

func defaults() prefs {
	p := prefs{Version: 1}
	for i := range p.Buttons {
		p.Buttons[i] = i
	}
	for i := range p.Axes {
		p.Axes[i] = i + 1
	}
	return p
}
func (p prefs) valid() bool {
	if p.Version != 1 || p.Profile < 0 || p.Profile >= len(profiles) {
		return false
	}
	used := uint32(0)
	for i, x := range p.Buttons {
		if x == -1 && p.RawMapped && (i == 5 || i == 7 || i == 8) {
			continue
		}
		if x < 0 || x > 19 || used&(1<<x) != 0 {
			return false
		}
		used |= 1 << x
	}
	for _, x := range p.Axes {
		if x == 0 || x < -6 || x > 6 {
			return false
		}
	}
	return true
}
func (p prefs) apply(raw pad) pad {
	var out pad
	for i, x := range p.Buttons {
		if !p.RawMapped && raw.hasHat && i >= 11 {
			x = 16 + i - 11
		}
		if x >= 0 && raw.physical()&(1<<x) != 0 {
			out.buttons |= 1 << i
		}
	}
	for i, x := range p.Axes {
		if x > 0 {
			out.axes[i] = raw.axes[x-1]
		} else {
			out.axes[i] = int16(-max(-32767, int(raw.axes[-x-1])))
		}
	}
	if raw.hasHat {
		out.axes[4] = max(out.axes[4], 0)
		out.axes[5] = max(out.axes[5], 0)
	}
	if p.DigitalTriggers {
		for i := 0; i < 2; i++ {
			trigger := uint16(1) << (7 + i)
			out.axes[i+4] = 0
			if p.Buttons[7+i] == -1 {
				out.axes[i+4] = max(0, raw.axes[i+4])
				continue
			}
			if out.buttons&trigger != 0 {
				out.axes[i+4] = 32767
			}
			out.buttons &^= trigger
		}
	}
	return out
}
func settingsPath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "..", "preferences.json")
}
func readPrefs() prefs {
	f, e := os.Open(settingsPath())
	if e != nil {
		return defaults()
	}
	defer f.Close()
	var p prefs
	if json.NewDecoder(io.LimitReader(f, 2048)).Decode(&p) != nil || !p.valid() {
		return defaults()
	}
	return p
}
func (p prefs) save() bool {
	path := settingsPath()
	f, e := os.CreateTemp(filepath.Dir(path), ".prefs-*")
	if e != nil {
		return false
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(p)
	err := f.Close()
	return e == nil && err == nil && os.Rename(f.Name(), path) == nil
}
func (p pad) physical() uint32     { return uint32(p.buttons) | uint32(p.hat)<<16 }
func countPhysical(raw uint32) int { return bits.OnesCount32(raw) }
func (p *pad) applyHat(hat byte) {
	p.hasHat = true
	for i, mask := range []byte{1, 4, 8, 2} {
		if hat&mask != 0 {
			p.hat |= 1 << i
		}
	}
}
