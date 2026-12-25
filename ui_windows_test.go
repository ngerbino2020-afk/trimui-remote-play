package main

import "testing"

func TestMenuLoopOffline(t *testing.T) {
	// Start with A held, release, open the trust prompt, go back, open the
	// device test and exit twice. No action selects the network opt-in row.
	s := &screen{focused: true, samples: []pad{
		{buttons: okButton}, {}, {buttons: okButton}, {}, {buttons: back}, {},
		{buttons: down}, {}, {buttons: okButton}, {}, {buttons: back}, {}, {buttons: back}, {buttons: down},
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
