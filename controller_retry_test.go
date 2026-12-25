package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func controllerLink(t *testing.T) (*link, *sink) {
	t.Helper()
	dst := new(sink)
	l := &link{conn: dst, local: 1, remote: 2, phase: 4, io: newPipeline(), auth: protection{key: make([]byte, 16)}, pending: map[uint16]outstanding{}, hid: gamepad{enabled: true, opened: true, started: true}}
	now := time.Now()
	l.io.videoState(true, now)
	gen, _ := l.io.current()
	if !l.io.presented(&frame{generation: gen, created: now}, now) || !l.io.sample(pad{}, now) {
		t.Fatal("arming")
	}
	for i := 0; i < 20; i++ {
		l.command(9, nil)
		receiptFor(l, uint16(i), ack)
	}
	if l.acks != 20 {
		t.Fatal("missing control receipts")
	}
	dst.packets = nil
	return l, dst
}

func receiptFor(l *link, id uint16, kind byte) {
	l.datagram(packet{kind: kind, channel: 1, source: 2, target: 1, id: id, body: make([]byte, 4)}.marshal())
}

func controllerTick(l *link) {
	time.Sleep(40 * time.Millisecond)
	now := time.Now()
	gen, _ := l.io.current()
	l.io.presented(&frame{generation: gen, created: now}, now)
	l.maintain(now)
}

func TestControllerSingleLostReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, input := range []pad{{}, {buttons: 1}} {
			l, dst := controllerLink(t)
			l.io.sample(input, time.Now())
			l.report(true)
			// PC receives the report but never acknowledges this ID, even on
			// duplicates. Answer a later, independent full controller sample.
			for i := 0; i < 75 && l.err == nil; i++ {
				controllerTick(l)
				for _, q := range dst.packets {
					if q.id != 20 && q.kind == reliable && q.body[0] == 106 {
						receiptFor(l, q.id, ack)
					}
				}
			}
			if l.err != nil || len(l.pending) != 0 || l.acks != 21 {
				t.Fatalf("held=%d ack=%d pending=%d: %v", input.buttons, l.acks, len(l.pending), l.err)
			}
		}
	})
}

func TestControllerReleaseAndWrap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, dst := controllerLink(t)
		l.channel[1].next = 65535
		l.io.sample(pad{buttons: 1}, time.Now())
		l.report(false)
		l.io.sample(pad{}, time.Now())
		l.report(false)
		receiptFor(l, 0, ack)
		controllerTick(l)
		if len(dst.packets) != 2 || len(l.pending) != 0 || l.err != nil {
			t.Fatal("old press retried after acknowledged release", len(dst.packets), l.err)
		}
		l.io.sample(pad{buttons: 2}, time.Now())
		l.report(false)
		receiptFor(l, 65535, ack)
		if _, ok := l.pending[1]; !ok {
			t.Fatal("late ACK cleared newest press")
		}
	})
}

func TestControllerUnconfirmedRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, _ := controllerLink(t)
		l.io.sample(pad{buttons: 1}, time.Now())
		l.report(false)
		receiptFor(l, 20, ack)
		l.io.sample(pad{}, time.Now())
		l.report(true)
		for i := 0; i < 25 && l.err == nil; i++ {
			id := l.channel[1].next
			l.command(9, nil)
			receiptFor(l, id, ack)
			controllerTick(l)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "release") {
			t.Fatal("keepalives covered up controller failure")
		}
	})
}

func TestControllerIdleProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, scenario := range []string{"healthy", "no receipts", "no frames", "rejected"} {
			l, dst := controllerLink(t)
			l.report(true)
			if scenario == "rejected" {
				receiptFor(l, 20, nack)
			}
			for i := 0; i < 300 && l.err == nil; i++ {
				// No controller receipts. Only Steam keepalives are answered.
				if i%25 == 0 && scenario != "no receipts" {
					id := l.channel[1].next
					l.command(9, nil)
					receiptFor(l, id, ack)
				}
				if scenario == "no frames" {
					time.Sleep(40 * time.Millisecond)
					l.maintain(time.Now())
				} else {
					l.io.sample(pad{axes: [6]int16{int16(i), -13, 9, -10, 42, 0}}, time.Now())
					controllerTick(l)
				}
			}
			if scenario == "healthy" {
				if l.err != nil || len(l.pending) != 0 || len(dst.packets) > 54 {
					t.Fatal("idle timeout or retry flood", l.err, len(l.pending), len(dst.packets))
				}
				l.io.sample(pad{axes: [6]int16{13000}, buttons: 1}, time.Now())
				controllerTick(l)
				q := dst.packets[len(dst.packets)-1]
				if !l.pending[q.id].activeInput || l.hid.previous[16] != 1 || le.Uint16(l.hid.previous[:]) != 13000 {
					t.Fatal("first input suppressed")
				}
				receiptFor(l, q.id, ack)
				if len(l.pending) != 0 {
					t.Fatal("input not acknowledged")
				}
			} else if l.err == nil || !strings.Contains(l.err.Error(), "idle") {
				t.Fatal(scenario, l.err)
			}
		}
	})
}

func TestControllerRejectAndReorder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, dst := controllerLink(t)
		l.report(true)
		receiptFor(l, 20, nack)
		l.report(true)
		receiptFor(l, 21, ack)
		if _, ok := l.pending[20]; !ok {
			t.Fatal("NACK ignored")
		}
		controllerTick(l)
		if q := dst.packets[len(dst.packets)-1]; q.id != 20 || q.attempt != 1 {
			t.Fatal("rejected packet not retried")
		}
		receiptFor(l, 20, ack)
		l.io.sample(pad{buttons: 1}, time.Now())
		l.report(false)
		l.io.sample(pad{}, time.Now())
		controllerTick(l)
		for _, q := range dst.packets {
			if q.id == 22 && q.attempt > 0 {
				t.Fatal("stale press replayed after release")
			}
		}
		receiptFor(l, 22, ack)
		if _, ok := l.pending[23]; !ok {
			t.Fatal("out of order ACK retired release")
		}
	})
}
