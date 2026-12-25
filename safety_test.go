package main

import (
	"bytes"
	"errors"
	"io"
	"net/netip"
	"testing"
	"time"
)

func TestPresentationInterlocks(t *testing.T) {
	for _, reason := range []string{"freeze", "lock", "stop", "focus", "resume"} {
		t.Run(reason, func(t *testing.T) {
			p := newPipeline()
			now := time.Now()
			held := pad{buttons: okButton, axes: [6]int16{24000}}
			p.connected.Store(true)
			p.videoState(true, now)
			gen, _ := p.current()
			fresh := &frame{created: now, generation: gen}
			if p.sample(held, now) || !p.presented(fresh, now) {
				t.Fatal("first frame gate")
			}
			p.sample(held, now)
			if v, ok := p.controls(now); ok || v != (pad{}) {
				t.Fatal("held during start")
			}
			p.sample(pad{}, now)
			p.sample(held, now)
			if v, ok := p.controls(now); !ok || v != held {
				t.Fatal("input missing")
			}
			switch reason {
			case "freeze":
				now = now.Add(frameTimeout + time.Millisecond)
			case "lock":
				p.lockState(true, now)
				p.lockState(false, now)
			case "stop":
				p.videoState(false, now)
				p.videoState(true, now)
			case "focus":
				p.pause(true, false, now)
				p.pause(false, false, now)
			case "resume":
				p.pause(false, true, now)
			}
			if v, ok := p.controls(now); ok || v != (pad{}) {
				t.Fatal("stale input at sender")
			}
			if p.presented(fresh, now) {
				t.Fatal("old frame rearmed the pad")
			}
			gen, _ = p.current()
			if !p.presented(&frame{created: now, generation: gen}, now) {
				t.Fatal("fresh presentation")
			}
			p.sample(held, now)
			p.sample(pad{axes: held.axes}, now)
			if _, ok := p.controls(now); ok {
				t.Fatal("release required")
			}
			p.sample(pad{}, now)
			p.sample(held, now)
			if v, ok := p.controls(now); !ok || v != held {
				t.Fatal("failed to resume")
			}
			p.videoState(false, now)
			if !p.timedOut(now.Add(16 * time.Second)) {
				t.Fatal("timeout missing")
			}
		})
	}
}
func TestInitialFragmentAndRetry(t *testing.T) {
	var w ordered
	var got string
	emit := func(b []byte) { got += string(b) }
	early := packet{kind: continuation, id: 0, body: []byte("b")}
	if w.accept(early, emit) {
		t.Fatal("unconfirmed early ACK")
	}
	head := packet{kind: reliable, id: 65535, fragments: 1, body: []byte("a")}
	if !w.accept(head, emit) || got != "ab" || !w.accept(early, emit) || got != "ab" {
		t.Fatal("reorder or duplicate", got)
	}
	early.body = []byte("wrong")
	if w.accept(early, emit) || w.accept(packet{kind: reliable, id: 257, body: []byte("far")}, emit) {
		t.Fatal("bad duplicate/window")
	}
	s := new(sink)
	p := newPipeline()
	l := link{phase: 2, local: 1, remote: 2, conn: s, io: p, pending: map[uint16]outstanding{4: {q: packet{kind: reliable, channel: 1, id: 4}, sent: time.Now()}}}
	l.receive(packet{kind: nack, source: 2, target: 1, channel: 1, id: 4})
	l.maintain(time.Now())
	if len(s.packets) != 1 || s.packets[0].attempt != 1 {
		t.Fatal("NACK lost")
	}
	l.pending[4] = outstanding{q: packet{attempt: 20}}
	l.maintain(time.Now())
	if l.err == nil {
		t.Fatal("retry exhaustion was silent")
	}
}
func TestSessionBoundaries(t *testing.T) {
	var s sink
	l := link{local: 1, remote: 2, phase: 4, conn: &s, io: newPipeline(), audioChan: 3}
	l.io.videoState(true, time.Now())
	q := packet{kind: reliable, source: 2, target: 8, channel: 3, id: 8, body: append([]byte{1}, make([]byte, 14)...)}
	l.receive(q)
	q.target = 1
	q.source = 9
	l.receive(q)
	q.source = 2
	q.channel = 7
	l.receive(q)
	q.channel = 3
	q.fragments = 256
	l.receive(q)
	if len(s.packets) != 0 || len(l.io.audio) != 0 {
		t.Fatal("ACK for rejected data")
	}
	q.fragments = 0
	l.receive(q)
	l.receive(q)
	if len(s.packets) != 2 || len(l.io.audio) != 1 {
		t.Fatal("duplicate data")
	}
	b := q.marshal()
	b[0] &= 127
	if _, ok := decodePacket(b[:len(b)-4]); ok {
		t.Fatal("missing checksum accepted")
	}
	for _, ip := range []string{"10.0.0.0", "10.0.0.127", "10.0.0.23", "10.0.0.128", "192.168.0.1", "127.0.0.1"} {
		if neighbor(netip.MustParsePrefix("10.0.0.23/25"), netip.MustParseAddr(ip)) {
			t.Fatal(ip)
		}
	}
	if !neighbor(netip.MustParsePrefix("10.0.0.23/25"), netip.MustParseAddr("10.0.0.24")) {
		t.Fatal("on-link host")
	}
}
func TestRawControls(t *testing.T) {
	cfg := defaults()
	raw := pad{buttons: 1 << 11}
	raw.applyHat(2)
	if raw.physical() != (1<<11|1<<19) || cfg.apply(raw).buttons != right {
		t.Fatal("hat overlaps raw")
	}
	cfg.RawMapped = true
	cfg.Buttons[14] = 19
	if cfg.apply(raw).buttons != right|up {
		t.Fatal("independent mapping")
	}
	a := app{draft: cfg, rawMapping: true, step: 12}
	a.mapButton(1)
	if a.step != 13 || a.draft.Buttons[7] != -1 || !a.draft.valid() {
		t.Fatal("skip")
	}
	var e escapeGesture
	now := time.Now()
	if v, h := e.filter(pad{buttons: startKey}, uint32(startKey), now); h || v.buttons != 0 {
		t.Fatal("chord leaked")
	}
	v, h := e.filter(pad{buttons: chord | 2, axes: [6]int16{30000}}, uint32(chord|2), now.Add(time.Millisecond))
	if !h || v != (pad{}) {
		t.Fatal("active chord")
	}
	if v, h = e.filter(pad{buttons: 1}, 1, now); h || v != (pad{}) {
		t.Fatal("release chord")
	}
	e.filter(pad{}, 0, now)
	if v, h = e.filter(pad{}, 15, now); !h || v != (pad{}) {
		t.Fatal("emergency quit")
	}
}

type testCodec struct{ fakeMedia }

func (*testCodec) decodeAudio([]byte) []int16 { return make([]int16, 1920) }
func (*testCodec) decodeVideo(data []byte) (*frame, error) {
	col := [3]byte{81, 90, 240}
	if bytes.Equal(data, blueIDR) {
		col = [3]byte{41, 240, 110}
	} else if !bytes.Equal(data, redIDR) {
		return nil, malformed
	}
	f := &frame{w: 160, h: 96}
	for i, n := range []int{15360, 3840, 3840} {
		f.planes[i] = bytes.Repeat([]byte{col[i]}, n)
	}
	return f, nil
}
func TestBoundedCodecPipe(t *testing.T) {
	r, w := io.Pipe()
	out, in := io.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); defer in.Close(); serveCodec(r, in, &testCodec{}) }()
	b := &bridge{input: w, output: out, kill: func() { r.Close(); in.Close() }, wait: func() { <-done }}
	defer b.close()
	count := 0
	result := codecCheck(b, func(*frame) bool { count++; return true })
	if count != 2 || result != "H.264 red and blue frames and Opus passed." {
		t.Fatal(result)
	}
	if _, err := b.decodeVideo([]byte{1}); err != malformed {
		t.Fatal("decode error")
	}
	if err := serveCodec(bytes.NewReader([]byte{2, 255, 255, 255, 255}), io.Discard, &testCodec{}); !errors.Is(err, malformed) {
		t.Fatal("large request")
	}
}
func TestUntrustedWorkerDimensions(t *testing.T) {
	r, w := io.Pipe()
	b := &bridge{input: w, output: io.NopCloser(bytes.NewReader([]byte{2, 255, 255, 1, 0})), kill: func() { r.Close() }}
	go func() { io.Copy(io.Discard, r) }()
	_, err := b.decodeVideo(redIDR)
	w.Close()
	r.Close()
	if err != workerFailure {
		t.Fatal("oversized worker response")
	}
}
func TestNeutralReportAndBlockedRetry(t *testing.T) {
	p := newPipeline()
	now := time.Now()
	p.videoState(true, now)
	gen, _ := p.current()
	p.presented(&frame{generation: gen, created: now}, now)
	p.sample(pad{}, now)
	p.sample(pad{buttons: okButton}, now)
	s := new(sink)
	l := link{io: p, conn: s, phase: 4, pending: map[uint16]outstanding{}, hid: gamepad{enabled: true, started: true, opened: true}, auth: protection{key: make([]byte, 16)}}
	l.report(false)
	if l.hid.previous[16] != 1 {
		t.Fatal("expected active input")
	}
	p.pause(true, false, now)
	l.report(false)
	if l.hid.previous[16] != 0 || len(s.packets) != 2 {
		t.Fatal("neutral report missing")
	}
	delete(l.pending, 1)
	l.maintain(now.Add(time.Second))
	if l.err == nil || len(s.packets) != 2 {
		t.Fatal("retransmitted stale controls")
	}
}
func TestNegotiationAndChannelChecks(t *testing.T) {
	for _, tc := range []struct {
		kind, phase byte
		message     []byte
	}{
		{4, 3, []byte{10, 4, 16, 3, 24, 5}},
		{50, 4, []byte{16, 4, 24, 3}},
		{52, 4, []byte{8, 3, 16, 4}},
	} {
		key := make([]byte, 16)
		l := link{phase: int(tc.phase), offered: true, audioChan: 3, videoChan: 4, auth: protection{key: key}, io: newPipeline()}
		sender := protection{key: key}
		l.control(append([]byte{tc.kind}, sender.seal(tc.message)...))
		if l.err == nil {
			t.Fatal("unsupported stream configuration", tc.kind)
		}
	}
}
