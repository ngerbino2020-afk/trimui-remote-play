package main

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestControlProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key := make([]byte, 16)
		dst := new(sink)
		l := link{conn: dst, local: 13, io: newPipeline(), auth: protection{key: key}, pending: map[uint16]outstanding{}, settings: profiles[0]}
		l.hid.enabled = true
		pc := protection{key: key}
		l.receive(packet{kind: connected, source: 18, target: 13})
		var id uint16
		host := func(k byte, m message) {
			if k != 7 && k != 2 {
				m = pc.seal(m)
			}
			l.receive(packet{kind: reliable, source: 18, target: 13, channel: 1, id: id, body: append([]byte{k}, m...)})
			id++
		}
		// Drop every standalone setup ACK. The host still processes the requests.
		host(7, nil)
		host(2, message{}.n(1, 0))
		host(3, message{}.n(2, 3).n(3, 4).n(4, 1))
		host(4, message{}.b(1, message{}.n(2, 3).n(3, 4).n(5, 1)))
		host(52, message{}.n(1, 4).n(2, 4))
		host(106, message{}.b(1, message{}.n(1, 7).b(2, message{}.b(1, message{}.s(2, "sdl://0")))))
		host(106, message{}.b(1, message{}.b(11, nil)))
		if l.phase != 4 || !l.hid.started || !l.hid.opened || l.err != nil {
			t.Fatal("setup", l.err)
		}
		// Only acknowledge the HID open response and initial neutral report.
		for _, q := range dst.packets {
			if q.kind == reliable && q.id >= 5 {
				l.receive(packet{kind: ack, source: 18, target: 13, channel: 1, id: q.id})
			}
		}
		gen, _ := l.io.current()
		start := time.Now()
		for tick := 0; tick < 300; tick++ {
			now := time.Now()
			if !l.io.presented(&frame{generation: gen, created: now}, now) {
				t.Fatal("lost display")
			}
			if tick%25 == 0 {
				l.command(9, nil)
			}
			l.maintain(now)
			if l.err != nil {
				t.Fatalf("stream ended after %s: %v", now.Sub(start), l.err)
			}
			time.Sleep(40 * time.Millisecond)
		}
		for _, q := range dst.packets {
			if q.kind == reliable && q.attempt > 0 && q.body[0] != 9 {
				t.Fatal("retried confirmed setup", q.id)
			}
		}
		if len(l.pending) > 5 {
			t.Fatal("unbounded outstanding keepalives", len(l.pending))
		}
	})
}

func TestLateControlAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := link{conn: new(sink), local: 1, remote: 2, phase: 4, io: newPipeline(), auth: protection{key: make([]byte, 16)}, pending: map[uint16]outstanding{}}
		l.hidMessage(2, nil)
		q := packet{kind: nack, source: 2, target: 1, channel: 1}
		for i := 0; i < 300; i++ {
			l.receive(q)
			l.maintain(time.Now())
			if l.err != nil {
				t.Fatalf("duplicate NACKs exhausted retries at tick %d: %v", i, l.err)
			}
			time.Sleep(4 * time.Millisecond)
		}
		if len(l.pending) != 1 {
			t.Fatal("negative reply counted as success")
		}
		q.kind = ack
		for _, bad := range []packet{
			{kind: ack, source: 3, target: 1, channel: 1},
			{kind: ack, source: 2, target: 3, channel: 1},
			{kind: ack, source: 2, target: 1, channel: 2},
			{kind: ack, source: 2, target: 1, channel: 1, id: 1},
			{kind: ack, source: 2, target: 1, channel: 1, fragments: 1},
		} {
			l.receive(bad)
		}
		if len(l.pending) != 1 {
			t.Fatal("mismatched ACK released message")
		}
		wire := q.marshal()
		wire[0] &= 127
		l.datagram(wire[:len(wire)-4])
		wire[0] |= 128
		wire[len(wire)-1] ^= 1
		l.datagram(wire)
		if len(l.pending) != 1 || l.bareAcks != 1 || l.acks != 0 {
			t.Fatal("unchecked ACK accepted")
		}
		l.datagram(q.marshal())
		if len(l.pending) != 0 || l.acks != 1 {
			t.Fatal("late ACK ignored")
		}
	})
}

func TestLostControllerAck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := link{conn: new(sink), local: 1, remote: 2, phase: 4, io: newPipeline(), auth: protection{key: make([]byte, 16)}, pending: map[uint16]outstanding{}}
		l.io.videoState(true, time.Now())
		gen, _ := l.io.current()
		l.hid = gamepad{enabled: true, opened: true, started: true}
		now := time.Now()
		l.io.presented(&frame{generation: gen, created: now}, now)
		l.io.sample(pad{}, now)
		l.io.sample(pad{buttons: 1}, now)
		l.report(false)
		if !l.pending[0].activeInput {
			t.Fatal("missing button report")
		}
		for i := 0; i < 25 && l.err == nil; i++ {
			now := time.Now()
			l.io.presented(&frame{generation: gen, created: now}, now)
			l.maintain(now)
			time.Sleep(40 * time.Millisecond)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "Controller") {
			t.Fatal("unconfirmed input must fail even with fresh video", l.err)
		}
	})
}

func TestStalledKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := link{conn: new(sink), local: 1, remote: 2, phase: 4, io: newPipeline(), auth: protection{key: make([]byte, 16)}, pending: map[uint16]outstanding{}}
		l.io.videoState(true, time.Now())
		gen, _ := l.io.current()
		l.io.presented(&frame{generation: gen, created: time.Now()}, time.Now())
		l.command(9, nil)
		for i := 0; i < 100 && l.err == nil; i++ {
			// Receiving unrelated traffic cannot substitute for a rendered picture.
			l.last = time.Now()
			l.maintain(time.Now())
			time.Sleep(40 * time.Millisecond)
		}
		if l.err == nil || !strings.Contains(l.err.Error(), "Keepalive") {
			t.Fatal("stalled stream kept alive", l.err)
		}
	})
}
