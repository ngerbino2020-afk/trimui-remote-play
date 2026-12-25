package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Exercise the protected host-to-client path without a network connection.
func setupPeer(t *testing.T) (*link, func(int, message)) {
	t.Helper()
	l, _ := controllerLink(t)
	l.hid = gamepad{announced: true, enabled: true}
	l.announce()
	pc := protection{key: make([]byte, 16)}
	var seq uint16
	send := func(op int, p message) {
		msg := message{}.b(1, message{}.n(1, uint64(seq)+1).b(op, p))
		l.datagram(packet{kind: reliable, source: 2, target: 1, channel: 1, id: seq, body: append([]byte{106}, pc.seal(msg)...)}.marshal())
		seq++
	}
	send(2, message{}.b(1, message{}.s(2, "sdl://0")))
	return l, send
}

func TestPadSetupMissingReceipts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, send := setupPeer(t)
		send(7, message{}.n(1, 1).b(2, []byte{4}).n(3, 21))
		send(9, message{}.n(1, 1))
		send(11, message{}.n(1, 1).n(2, 48))
		if !l.hid.started || !l.hid.opened {
			t.Fatal("pad startup")
		}
		// Only the neutral input is acknowledged, not the setup replies.
		receiptFor(l, l.channel[1].next-1, ack)
		for i := 0; i < 300 && l.err == nil; i++ {
			controllerTick(l)
		}
		if l.err != nil || len(l.pending) != 0 {
			t.Fatal("idle after setup", l.err, len(l.pending))
		}
		l.io.sample(pad{buttons: up}, time.Now())
		controllerTick(l)
		if le.Uint16(l.hid.previous[16:]) != up {
			t.Fatal("D-pad blocked")
		}
		receiptFor(l, l.channel[1].next-1, ack)
		l.io.sample(pad{}, time.Now())
		controllerTick(l)
		if le.Uint16(l.hid.previous[16:]) != 0 {
			t.Fatal("release blocked")
		}
	})
}

func TestPadSetupCannotConfirmWrongDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, send := setupPeer(t)
		send(11, message{}.n(1, 99))
		send(11, message{}.b(1, []byte{1}))
		send(11, message{}.n(1, 1).n(1, 2))
		if l.hid.started {
			t.Fatal("started unrelated device")
		}
		for i := 0; i < 100 && l.err == nil; i++ {
			controllerTick(l)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "open") {
			t.Fatal("unconfirmed open", l.err)
		}
	})
}

func TestPadSetupExplicitRejection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, send := setupPeer(t)
		receiptFor(l, l.channel[1].next-1, nack)
		send(11, message{}.n(1, 1))
		receiptFor(l, l.channel[1].next-1, ack)
		for i := 0; i < 100 && l.err == nil; i++ {
			controllerTick(l)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "NACK 1") {
			t.Fatal("NACK was ignored", l.err)
		}
	})
}

func TestPadSetupDuringSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, send := setupPeer(t)
		send(11, message{}.n(1, 1))
		original := l.channel[1].next - 1
		send(7, message{}.n(1, 1).b(2, []byte{2}))
		feature := l.channel[1].next - 1
		receiptFor(l, original, ack)
		if _, ok := l.pending[feature]; !ok {
			t.Fatal("older report cleared newer feature reply")
		}
		l.command(9, nil)
		receiptFor(l, l.channel[1].next-1, ack)
		if _, ok := l.pending[feature]; !ok {
			t.Fatal("unrelated ACK released feature")
		}
		for i := 0; i < 10; i++ {
			controllerTick(l)
			if l.hid.serial > 1 {
				break
			}
		}
		if l.hid.serial != 2 {
			t.Fatal("no current sample", l.hid.serial)
		}
		receiptFor(l, l.channel[1].next-1, ack)
		if len(l.pending) != 0 || l.err != nil {
			t.Fatal("stale setup", l.err, len(l.pending))
		}
	})
}

func TestPadSetupDoesNotConfirmButton(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, send := setupPeer(t)
		send(11, message{}.n(1, 1))
		receiptFor(l, l.channel[1].next-1, ack)
		l.io.sample(pad{buttons: 1}, time.Now())
		controllerTick(l)
		press := l.channel[1].next - 1
		send(9, message{}.n(1, 1))
		send(12, message{}.n(1, 1))
		if !l.pending[press].activeInput {
			t.Fatal("refresh cleared an outstanding press")
		}
		for i := 0; i < 25 && l.err == nil; i++ {
			controllerTick(l)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "Controller timeout") {
			t.Fatal("lost input ignored", l.err)
		}
	})
}
