package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"time"
)

const (
	probe        = 0
	connect      = 1
	connected    = 2
	lossy        = 3
	piece        = 4
	reliable     = 5
	continuation = 6
	ack          = 7
	nack         = 8
	disconnect   = 9
	maxFrame     = 4 << 20
)

var checksum = crc32.MakeTable(crc32.Castagnoli)
var epoch = time.Now()

func stamp() uint32 {
	dt := time.Since(epoch)
	return uint32(uint64(dt/time.Second)<<16 | uint64(dt%time.Second)*65536/1e9)
}

type packet struct {
	kind, channel, source, target, attempt byte
	fragments, id                          uint16
	body                                   []byte
}

func (q packet) marshal() []byte {
	b := make([]byte, 13, 17+len(q.body))
	b[0] = 128 | q.kind
	b[1] = q.attempt
	b[2] = q.source
	b[3] = q.target
	b[4] = q.channel
	le.PutUint16(b[5:], q.fragments)
	le.PutUint16(b[7:], q.id)
	le.PutUint32(b[9:], stamp())
	b = append(b, q.body...)
	return le.AppendUint32(b, crc32.Checksum(b, checksum))
}
func decodePacket(p []byte) (packet, bool) {
	if len(p) < 17 || len(p) > 8192 || p[4] >= 32 || p[0]&128 == 0 || p[0]&127 > disconnect {
		return packet{}, false
	}
	n := len(p) - 4
	if crc32.Checksum(p[:n], checksum) != le.Uint32(p[n:]) {
		return packet{}, false
	}
	p = p[:n]
	return packet{p[0] & 127, p[4], p[2], p[3], p[1], le.Uint16(p[5:]), le.Uint16(p[7:]), p[13:]}, true
}

type receipt struct {
	id        uint16
	kind      byte
	fragments uint16
	crc       uint32
}

func (q packet) receipt() receipt {
	return receipt{q.id, q.kind, q.fragments, crc32.Checksum(q.body, checksum)}
}

type ordered struct {
	start     bool
	next      uint16
	slots     map[uint16]packet
	delivered [256]receipt
}

// An early continuation is kept provisionally. Withhold its ACK until the
// first header establishes the receive window, so it is safe to prune it.
func (w *ordered) accept(q packet, emit func([]byte)) bool {
	if len(q.body) == 0 || q.kind != reliable && q.kind != continuation || q.kind == reliable && q.fragments >= 256 {
		return false
	}
	if w.slots == nil {
		w.slots = make(map[uint16]packet)
	}
	if !w.start {
		if q.kind == continuation {
			if len(w.slots) < 255 {
				q.body = bytes.Clone(q.body)
				w.slots[q.id] = q
			}
			return false
		}
		w.start = true
		w.next = q.id
		for k := range w.slots {
			if k-w.next >= 256 || k == w.next {
				delete(w.slots, k)
			}
		}
	}
	offset := q.id - w.next
	if offset >= 256 {
		return w.next-q.id <= 256 && w.delivered[q.id%256] == q.receipt()
	}
	if old, ok := w.slots[q.id]; ok {
		return old.kind == q.kind && old.fragments == q.fragments && bytes.Equal(old.body, q.body)
	}
	if offset == 0 && q.kind != reliable {
		return false
	}
	if q.kind == reliable {
		for j := uint16(1); j <= q.fragments; j++ {
			if other, ok := w.slots[q.id+j]; ok && other.kind != continuation {
				return false
			}
		}
		for j := uint16(1); j <= offset; j++ {
			if prev, ok := w.slots[q.id-j]; ok && prev.kind == reliable && prev.fragments >= j {
				return false
			}
		}
	}
	q.body = bytes.Clone(q.body)
	w.slots[q.id] = q
	for {
		h, ok := w.slots[w.next]
		if !ok || h.kind != reliable {
			return true
		}
		size := len(h.body)
		for j := uint16(1); j <= h.fragments; j++ {
			x, ok := w.slots[w.next+j]
			if !ok || x.kind != continuation {
				return true
			}
			size += len(x.body)
		}
		p := make([]byte, 0, size)
		for j := uint16(0); j <= h.fragments; j++ {
			x := w.slots[w.next]
			w.delivered[w.next%256] = x.receipt()
			delete(w.slots, w.next)
			w.next++
			p = append(p, x.body...)
		}
		emit(p)
	}
}

type fragments struct {
	base       uint16
	parts      [][]byte
	left, size int
}

func (f *fragments) accept(p packet, emit func([]byte)) {
	if p.kind == lossy {
		*f = fragments{}
		if p.fragments == 0 {
			emit(p.body)
			return
		}
		if p.fragments > 2048 {
			return
		}
		f.base = p.id
		f.left = int(p.fragments) + 1
		f.parts = make([][]byte, f.left)
	}
	i := int(p.id - f.base)
	if i >= len(f.parts) || f.parts[i] != nil || len(p.body) == 0 {
		return
	}
	f.size += len(p.body)
	if f.size > maxFrame {
		*f = fragments{}
		return
	}
	f.parts[i] = bytes.Clone(p.body)
	f.left--
	if f.left == 0 {
		whole := bytes.Join(f.parts, nil)
		*f = fragments{}
		emit(whole)
	}
}

type outstanding struct {
	q                          packet
	sent                       time.Time
	hidKind                    int
	setupOp                    int
	setupOK                    bool
	deviceEpoch, samplesAtSend uint64
	activeInput                bool
	sampleID                   uint64
	snapshot                   [48]byte
	initialIdle, rejected      bool
	acksAtSend                 uint32
	generation                 uint64
}
type link struct {
	conn          interface{ Write([]byte) (int, error) }
	local, remote byte
	auth          protection
	phase         int
	offered       bool
	channel       [32]struct {
		ordered
		fragments
		next uint16
	}
	pending                  map[uint16]outstanding
	acks, nacks, bareAcks    uint32
	last, sentInput, refresh time.Time
	user                     uint64
	settings                 profile
	hid                      gamepad
	videoChan, audioChan     byte
	pictures                 assembler
	io                       *pipeline
	err                      error
}

func (l *link) send(q packet) {
	q.source = l.local
	if q.kind != probe {
		q.target = l.remote
	}
	if _, e := l.conn.Write(q.marshal()); e != nil {
		l.err = noNetwork
	}
}
func (l *link) command(k byte, m message) {
	if k != 1 && k != 6 {
		m = l.auth.seal(m)
	}
	if len(l.pending) >= 128 || len(m) > 1399 {
		l.err = errors.New("Control channel overloaded")
		return
	}
	id := l.channel[1].next
	l.channel[1].next++
	q := packet{kind: reliable, channel: 1, id: id, body: append([]byte{k}, m...)}
	l.pending[id] = outstanding{q: q, sent: time.Now()}
	l.send(q)
}

// A specific reply can prove delivery when the separate transport ACK
// was lost. Do not infer delivery of other packets from sequence order.
func (l *link) confirmed(kind byte, hidKind int) {
	for id, p := range l.pending {
		if len(p.q.body) > 0 && p.q.body[0] == kind && p.hidKind == hidKind {
			delete(l.pending, id)
		}
	}
}

func (l *link) ping(b []byte) {
	if len(b) < 5 || b[0] != 1 {
		return
	}
	n := int(le.Uint32(b[1:]))
	if n > len(b)-5 {
		return
	}
	p := parse(b[5 : 5+n])
	if p == nil {
		return
	}
	data := message{}.n(1, p.number(1, 0)).n(2, uint64(13+len(b)))
	reply := append(le.AppendUint32([]byte{2}, uint32(len(data))), data...)
	if size := int(p.number(2, 0)); size > 13+len(reply) && size <= 1596 {
		reply = append(reply, bytes.Repeat([]byte{254}, size-13-len(reply))...)
	}
	l.send(packet{body: reply})
}
func (l *link) resetChannel(c byte) {
	if c < 2 {
		return
	}
	l.channel[c].ordered = ordered{}
	l.channel[c].fragments = fragments{}
}
func (l *link) receive(q packet) {
	if q.channel >= 32 || l.err != nil {
		return
	}
	if q.kind == probe {
		if q.channel == 0 && (q.target == 0 || q.target == l.local) {
			l.ping(q.body)
		}
		return
	}
	if q.target != l.local {
		return
	}
	if q.kind == connected && l.phase == 0 && q.channel == 0 {
		l.remote = q.source
		l.phase = 1
		l.last = time.Now()
		l.command(6, message{}.b(1, nil))
		return
	}
	if l.phase == 0 || q.source != l.remote {
		return
	}
	c := q.channel
	if q.kind == disconnect {
		l.err = errors.New("Steam ended the connection")
		return
	}
	if q.kind == ack || q.kind == nack {
		if item, ok := l.pending[q.id]; c == 1 && ok && q.fragments == item.q.fragments {
			if q.kind == ack {
				l.acks++
				delete(l.pending, q.id)
				if item.sampleID != 0 {
					l.receivedSample(item.sampleID)
				}
			} else {
				l.nacks++
				// Only expedite the first retry. A burst of duplicate NACKs
				// must not consume the whole budget in a single network tick.
				if item.q.attempt == 0 {
					item.sent = time.Time{}
				}
				item.rejected = true
				l.pending[q.id] = item
			}
		}
		return
	}
	if c == 0 || c != 1 && c != l.videoChan && c != l.audioChan {
		return
	}
	if c != 1 && l.phase != 4 {
		return
	}
	if c == 1 && q.kind != reliable && q.kind != continuation {
		return
	}
	deliver := func(p []byte) {
		if l.err != nil {
			return
		}
		if c == 1 {
			l.last = time.Now()
			l.control(p)
			return
		}
		if l.phase != 4 || len(p) < 13 || p[0] != 1 {
			return
		}
		l.last = time.Now()
		if c == l.videoChan {
			l.pictures.add(p, l.auth.key, l.io)
		} else if c == l.audioChan && len(p) <= 4109 {
			l.io.enqueueAudio(p[13:])
		}
	}
	switch q.kind {
	case reliable, continuation:
		if l.channel[c].ordered.accept(q, deliver) {
			l.send(packet{kind: ack, channel: c, id: q.id, body: le.AppendUint32(nil, stamp())})
		}
	case lossy, piece:
		l.channel[c].fragments.accept(q, deliver)
	}
}
func (l *link) datagram(b []byte) {
	if q, ok := decodePacket(b); ok {
		l.receive(q)
	} else if len(b) >= 13 && len(b) <= 17 && b[0] == ack && b[2] == l.remote && b[3] == l.local && b[4] == 1 && l.phase != 0 {
		// Count, but never accept, checksum-free ACKs for this connection.
		l.bareAcks++
	}
}

func (item outstanding) padStage() string {
	if item.hidKind == 1 {
		return "announce"
	}
	switch item.setupOp {
	case 2:
		return "open"
	case 5:
		return "read"
	case 7:
		return "feature"
	case 8, 9, 10:
		return "identity"
	}
	return "setup"
}

func (l *link) maintain(now time.Time) {
	if l.phase == 4 && now.Sub(l.sentInput) >= 4*time.Millisecond {
		// If the latest receipt is missing, sample the current state
		// once under a fresh ID. Keep the original deadline running.
		if !l.hid.recheck.IsZero() && !now.Before(l.hid.recheck) {
			p, ok := l.pending[l.hid.recheckID]
			l.hid.recheck = time.Time{}
			l.report(ok && p.sampleID == l.hid.serial)
			if p.snapshot == l.hid.previous {
				l.hid.recheck = time.Time{}
			}
		} else {
			l.report(false)
		}
		l.sentInput = now
	}
	if l.err != nil {
		return
	}
	refreshPad := false
	for id, p := range l.pending {
		// Keep the original short retry window for button/axis reports.
		// Space other retries out to 40, 80, then 160 ms on a busy link.
		delay := 40 * time.Millisecond
		if p.initialIdle || (p.hidKind != 3 && !p.activeInput) {
			delay <<= min(p.q.attempt, 2)
		}
		if now.Sub(p.sent) >= delay {
			if p.q.attempt >= 20 {
				stage := "Setup"
				if len(p.q.body) > 0 {
					switch p.q.body[0] {
					case 9:
						// A redundant heartbeat is not an input receipt. It may
						// expire only while a new picture is actually on screen.
						if l.phase == 4 && l.io.freshPicture(now) {
							delete(l.pending, id)
							continue
						}
						stage = "Keepalive"
					case 106:
						if p.hidKind == 3 {
							// Before the first input there is no pressed button
							// to release. Require independent host progress.
							if p.initialIdle && !p.rejected && !l.hid.hadInput && l.phase == 4 && l.acks != p.acksAtSend && l.io.freshPicture(now) {
								delete(l.pending, id)
								continue
							}
							state := "release"
							if p.initialIdle {
								state = "idle"
							} else if p.activeInput {
								state = "input"
							}
							l.err = fmt.Errorf("Controller timeout (%s, pad %d/%d, ACK %d, NACK %d)", state, l.hid.receipts, l.hid.serial, l.acks, l.nacks)
							return
						}
						l.err = fmt.Errorf("Gamepad %s timeout (start %d, ACK %d, NACK %d)", p.padStage(), flag(l.hid.started), l.acks, l.nacks)
						return
					}
				}
				l.err = fmt.Errorf("%s timeout (ACK %d, NACK %d, bare %d)", stage, l.acks, l.nacks, l.bareAcks)
				return
			}
			if p.activeInput {
				gen, _ := l.io.current()
				if _, allowed := l.io.controls(now); !allowed || p.generation != gen || !l.hid.enabled || !l.hid.opened || !l.hid.started {
					l.err = errors.New("Input interrupted. Reconnect to continue.")
					return
				}
			}
			// A lost post-start feature reply receipt may need fresh
			// evidence of controller progress. Request one current sample.
			if p.q.attempt == 2 && p.setupFor(l.hid.deviceEpoch) && l.hid.started && p.samplesAtSend == l.hid.serial {
				refreshPad = true
			}
			p.q.attempt++
			p.sent = now
			l.pending[id] = p
			if p.sampleID != 0 && p.snapshot != l.hid.previous {
				// Do not replay an obsolete button press while waiting
				// for the host to acknowledge its replacement.
				continue
			}
			l.send(p.q)
		}
	}
	if l.phase != 4 {
		return
	}
	if refreshPad && l.err == nil {
		l.report(true)
	}
	if l.videoChan != 0 && now.Sub(l.refresh) >= 100*time.Millisecond && l.io.needKey.Swap(false) {
		l.refresh = now
		seq := &l.channel[l.videoChan].next
		l.send(packet{kind: lossy, channel: l.videoChan, id: *seq, body: []byte{2}})
		*seq++
	}
}
func stream(ctx context.Context, network network, g grant, user uint64, p profile, pipe *pipeline) error {
	defer clear(g.key)
	if !network.local(g.target.Addr()) || g.target.Port() < 1024 || len(g.key) != 16 && len(g.key) != 32 {
		return malformed
	}
	c, e := network.dial(g.target)
	if e != nil {
		return noNetwork
	}
	defer c.Close()
	c.SetReadBuffer(4 << 20)
	l := &link{conn: c, local: byte(random64()%255 + 1), user: user, settings: p, io: pipe, auth: protection{key: g.key}, pending: make(map[uint16]outstanding)}
	l.hid.enabled = true
	defer func() {
		if l.phase > 0 {
			pipe.pause(true, true, time.Now())
			l.report(true)
			for i := 0; i < 3; i++ {
				l.send(packet{kind: disconnect})
			}
		}
	}()
	start := time.Now()
	next := start
	keep := start
	attempts := 0
	buf := make([]byte, 8193)
	for l.err == nil {
		now := time.Now()
		select {
		case <-ctx.Done():
			return nil
		case e := <-pipe.failure:
			return e
		default:
		}
		if l.phase == 0 && !now.Before(next) {
			if attempts >= 20 {
				return errors.New("Connection timed out")
			}
			attempts++
			l.send(packet{kind: connect, body: le.AppendUint32(nil, 0x3c8f3dc7)})
			next = now.Add(500 * time.Millisecond)
		}
		if l.phase != 0 && now.Sub(l.last) > 10*time.Second {
			return errors.New("No data from the PC for 10 seconds")
		}
		if l.phase < 4 && now.Sub(start) > 30*time.Second {
			return errors.New("Negotiation timed out")
		}
		if l.phase == 4 && !now.Before(keep) {
			l.command(9, nil)
			keep = now.Add(time.Second)
		}
		l.maintain(now)
		c.SetReadDeadline(now.Add(4 * time.Millisecond))
		for i := 0; i < 96; i++ {
			n, e := c.Read(buf)
			if e != nil {
				if timeout(e) {
					break
				}
				return noNetwork
			}
			l.datagram(buf[:n])
			if l.err != nil {
				break
			}
		}
	}
	return l.err
}
