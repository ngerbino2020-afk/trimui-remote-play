package main

import (
	"errors"
	"time"
)

type pad struct {
	hat     uint8
	hasHat  bool
	axes    [6]int16
	buttons uint16
}
type buzz struct {
	low, high uint16
	duration  uint32
}
type gamepad struct {
	enabled, announced, opened, started bool
	version                             byte
	previous                            [48]byte
	serial, receipts                    uint64
	deviceEpoch                         uint64
	recheck                             time.Time
	recheckID                           uint16
	hadInput                            bool
}

func encodePad(p pad, v byte) (b [48]byte) {
	for i, a := range p.axes {
		le.PutUint16(b[i*2:], uint16(a))
	}
	le.PutUint16(b[16:], p.buttons)
	b[27] = v
	return
}
func (l *link) hidMessage(k int, m message) {
	id := l.channel[1].next
	l.command(106, message{}.b(1, message{}.b(k, m)))
	if item, ok := l.pending[id]; ok {
		item.hidKind = k
		l.pending[id] = item
	}
}

// Remove small center fluctuations only in the transmitted stick/trigger
// sample. Device check and button mapping still see the original SDL values.
func controllerSample(p pad) pad {
	for i, v := range p.axes {
		limit := int16(1024)
		if i >= 4 {
			limit = 256
		}
		if v >= -limit && v <= limit {
			p.axes[i] = 0
		}
	}
	return p
}

func (l *link) report(force bool) {
	h := &l.hid
	if !h.enabled || !h.started || !h.opened {
		return
	}
	gen, _ := l.io.current()
	now := time.Now()
	p, _ := l.io.controls(now)
	p = controllerSample(p)
	report := encodePad(p, h.version)
	if !force && report == h.previous {
		return
	}
	h.previous = report
	id := l.channel[1].next
	l.hidMessage(3, message{}.b(1, message{}.n(1, 1).b(2, message{}.b(1, report[:]))))
	if item, ok := l.pending[id]; ok && l.err == nil {
		h.serial++
		h.recheckID = id
		h.recheck = now.Add(160 * time.Millisecond)
		item.generation = gen
		item.activeInput = p.buttons != 0 || p.axes != [6]int16{}
		h.hadInput = h.hadInput || item.activeInput
		item.initialIdle = !h.hadInput
		item.acksAtSend = l.acks
		item.sampleID = h.serial
		item.snapshot = report
		l.pending[id] = item
	}
}

// Reports carry the entire pad state. An acknowledged newer snapshot
// supersedes an older sample, but is not a cumulative transport ACK.
// Never drop an explicit NACK, an unrelated response or a newer sample.
func (l *link) receivedSample(sampleID uint64) {
	h := &l.hid
	h.receipts++
	if sampleID == h.serial {
		h.recheck = time.Time{}
	}
	for id, older := range l.pending {
		// A reply sent after subscription can retire once the same
		// device has a receipt for a report sent after that reply.
		if h.opened && h.started && older.setupFor(h.deviceEpoch) && sampleID > older.samplesAtSend {
			delete(l.pending, id)
		}
		if older.sampleID != 0 && older.sampleID < sampleID && !older.rejected {
			delete(l.pending, id)
		}
	}
}
func (l *link) announce() {
	linux := int64(-203)
	dev := message{}.n(1, 0).s(2, "sdl://0").n(3, 0x045e).n(4, 0x028e).n(6, 0x0114).s(8, deviceName).n(9, 1).n(10, 5).n(12, uint64(linux)).n(13, 1).n(15, 0x8343ff)
	l.hidMessage(1, message{}.b(1, dev))
}

// Starting or refreshing the report subscription and closing the handle
// are protected host actions that end setup for this particular open.
func (l *link) finishPadSetup() {
	for id, item := range l.pending {
		if item.setupFor(l.hid.deviceEpoch) {
			delete(l.pending, id)
		}
	}
}

func (item outstanding) setupFor(epoch uint64) bool {
	return item.hidKind == 2 && item.setupOK && !item.rejected && item.deviceEpoch == epoch
}

func validPadHandle(p fields) bool {
	seen := false
	for _, x := range p {
		if x.tag != 1 {
			continue
		}
		if seen || x.isBytes || x.num != 1 {
			return false
		}
		seen = true
	}
	return true
}

func (l *link) handlePad(m fields) {
	h := &l.hid
	var op int
	respond := func(result int64, buf []byte) {
		r := message{}.n(1, m.number(1, 0)).n(2, uint64(result))
		if buf != nil {
			r = r.b(3, buf)
		}
		id := l.channel[1].next
		l.hidMessage(2, r)
		if item, ok := l.pending[id]; ok && l.err == nil {
			item.setupOp = op
			item.setupOK = h.opened && result >= 0
			item.deviceEpoch = h.deviceEpoch
			item.samplesAtSend = h.serial
			l.pending[id] = item
		}
	}
	for _, v := range m {
		if !v.isBytes {
			continue
		}
		p := parse(v.data)
		if p == nil {
			return
		}
		op = v.tag
		// We return handle 1. Permit an omitted handle for the single
		// open device, but reject incorrect or malformed explicit IDs.
		if op != 2 && (!h.opened || !validPadHandle(p)) {
			continue
		}
		switch op {
		case 2:
			if string(parse(p.bytes(1)).bytes(2)) == "sdl://0" {
				h.deviceEpoch++
				h.opened = true
				h.started = false
				h.recheck = time.Time{}
				l.confirmed(106, 1) // Host recognized the advertised device.
				h.previous = [48]byte{}
				respond(1, nil)
			} else {
				respond(-1, nil)
			}
		case 3, 13:
			l.finishPadSetup()
			h.recheck = time.Time{}
			h.opened = false
			h.started = false
		case 4:
			b := p.bytes(2)
			if len(b) < 2 {
				continue
			}
			if b[0] == 9 {
				h.version = b[1]
			}
			if b[0] == 1 && len(b) >= 9 && h.opened {
				l.io.rumble.Store(&buzz{le.Uint16(b[1:]), le.Uint16(b[3:]), min(2000, le.Uint32(b[5:]))})
			}
		case 5:
			// No queued bytes for this synchronous poll. Full reports
			// are sent separately once the host subscribes.
			respond(0, nil)
		case 7:
			b := p.bytes(2)
			if len(b) == 0 {
				continue
			}
			out := []byte{b[0], 0}
			switch b[0] {
			case 2:
				out[1] = 5
			case 4:
				out = make([]byte, 21)
				out[0] = 4
				out[1] = 1
				le.PutUint32(out[3:], 31)
			}
			respond(0, out)
		case 8, 9, 10:
			respond(0, []byte{0})
		case 11, 12:
			if op == 11 {
				h.started = true
			}
			if h.started {
				l.finishPadSetup()
				l.report(true)
			}
		}
	}
}
func flag(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}
func (l *link) negotiate(m fields) {
	if !m.contains(3, 4) {
		l.err = errors.New("Host needs H.264 video")
		return
	}
	if !m.contains(2, 3) {
		l.err = errors.New("Host needs Opus audio")
		return
	}
	l.offered = true
	l.hid.announced = m.number(4, 0) != 0
	mode := message{}.n(1, flag(m.number(1, 0) != 0)).n(2, 3).n(3, 4).n(5, flag(l.hid.announced)).n(6, 0)
	p := l.settings
	prefs := message{}.n(2, uint64(p.Width)).n(3, uint64(p.Height)).n(4, 30).n(5, 1).n(6, uint64(p.Kbps)).n(7, 1).n(11, 1).n(12, 2).n(13, 0)
	caps := message{}.s(1, deviceName).n(3, 10000).n(14, 3).n(15, 4)
	l.command(4, message{}.b(1, mode).b(2, prefs).b(3, caps))
}
func (l *link) control(buf []byte) {
	if len(buf) == 0 {
		return
	}
	k := buf[0]
	body := buf[1:]
	if k == 7 && l.phase == 1 {
		l.confirmed(6, 0)
		a := message{}.b(1, sessionProof(l.auth.key)).n(2, 1)
		if l.user != 0 {
			a = a.n(3, l.user)
		}
		l.command(1, a)
		l.phase = 2
		return
	}
	if k == 2 && l.phase == 2 {
		result := parse(body)
		if result == nil || result.number(1, 0) != 0 {
			l.err = errors.New("PC rejected authentication")
			return
		}
		l.confirmed(1, 0)
		l.phase = 3
		return
	}
	if l.phase < 3 || (l.phase == 3 && k != 3 && k != 4 && k != 83 && k != 129) || (l.phase == 4 && (k == 3 || k == 4)) {
		return
	}
	plain, ok := l.auth.open(body)
	if !ok {
		return
	}
	m := parse(plain)
	if m == nil {
		return
	}
	switch k {
	case 3:
		l.negotiate(m)
	case 4:
		agreed := parse(m.bytes(1))
		if !l.offered || agreed.number(2, 0) != 3 || agreed.number(3, 0) != 4 {
			l.err = errors.New("PC selected an unsupported streaming mode")
			return
		}
		l.hid.announced = l.hid.announced && agreed.number(5, 0) != 0
		l.confirmed(4, 0)
		l.command(5, nil)
		l.phase = 4
		if l.hid.announced {
			l.announce()
		}
		l.io.connected.Store(true)
		l.io.videoState(false, time.Now())
	case 50:
		ch := m.number(2, 0)
		if ch < 2 || ch > 31 || ch == uint64(l.videoChan) || m.number(3, 0) != 3 || m.number(5, 48000) != 48000 || m.number(6, 2) != 2 {
			l.err = errors.New("Unsupported audio format")
			return
		}
		l.confirmed(5, 0)
		l.resetChannel(l.audioChan)
		l.audioChan = byte(ch)
	case 51:
		l.resetChannel(l.audioChan)
		l.audioChan = 0
	case 52:
		ch := m.number(1, 0)
		if ch < 2 || ch > 31 || ch == uint64(l.audioChan) || m.number(2, 0) != 4 || m.number(4, 0) > 1920 || m.number(5, 0) > 1088 {
			l.err = errors.New("Unsupported video format")
			return
		}
		l.confirmed(5, 0)
		l.resetChannel(l.videoChan)
		l.videoChan = byte(ch)
		l.pictures = assembler{}
		l.io.videoState(true, time.Now())
	case 53:
		l.resetChannel(l.videoChan)
		l.videoChan = 0
		l.pictures = assembler{}
		l.io.videoState(false, time.Now())
		l.report(false)
	case 98:
		l.io.lockState(m.number(1, 0) == 4, time.Now())
		l.report(false)
	case 99:
		enabled := parse(m.bytes(1)).number(11, flag(l.hid.enabled)) != 0
		if l.hid.enabled != enabled {
			l.io.pause(false, true, time.Now())
			l.report(true)
			l.hid.enabled = enabled
		}
	case 106:
		if l.phase == 4 && l.hid.announced {
			for _, x := range m {
				if x.tag == 1 && x.isBytes {
					l.handlePad(parse(x.data))
				}
			}
		}
	case 83, 129:
		l.err = errors.New("Streaming stopped by PC")
	}
}
