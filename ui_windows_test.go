package main

import "testing"

func TestMenuLoopOffline(t *testing.T) {
	// Start with A held, release, open the trust prompt, go back, open the
	// device test and exit twice. No action selects the network opt-in row.
	s := &screen{focused: true, samples: []pad{
		{buttons: back}, {}, {buttons: back}, {}, {buttons: okButton}, {},
		{buttons: down}, {}, {buttons: back}, {}, {buttons: okButton}, {}, {buttons: okButton}, {buttons: down},
	}}
	run(s)
	if len(s.samples) != 1 || s.paints < 5 {
		t.Fatalf("unexpected loop end %d paints and %d samples left", s.paints, len(s.samples))
	}
}
func TestTrustDefaultsToBack(t *testing.T) {
	a := app{screen: &screen{}, config: defaults()}
	a.action(okButton, 0)
	if a.page != trust || a.selected != 0 || a.cancel != nil {
		t.Fatal("unexpected network action")
	}
	a.action(okButton, 0)
	if a.page != home || a.cancel != nil {
		t.Fatal("default action was not cancel")
	}
}

func TestPhysicalMenuControls(t *testing.T) {
	p := defaults()
	const physicalA = uint16(2)
	const physicalB = uint16(1)
	a := app{screen: &screen{}, config: p}
	if a.action(p.menuButtons(physicalA), 0) || a.page != trust || a.cancel != nil {
		t.Fatal("physical A did not select")
	}
	if a.action(p.menuButtons(physicalB), 0) || a.page != home {
		t.Fatal("physical B did not go back")
	}
	for _, key := range []uint16{physicalA, physicalB, physicalA | up, physicalB | down, up, physicalA | physicalB} {
		raw := pad{buttons: key}
		game := p.apply(raw)
		report := encodePad(game, 0)
		if game.buttons != key || le.Uint16(report[16:]) != key {
			t.Fatal("game controls changed")
		}
		if p.menuButtons(key)&^(physicalA|physicalB) != key&^(physicalA|physicalB) {
			t.Fatal("other menu buttons changed")
		}
	}
	p.Buttons[0], p.Buttons[1] = 1, 0
	if p.menuButtons(p.apply(pad{buttons: physicalA}).buttons) != okButton {
		t.Fatal("manual map swapped twice")
	}
}
