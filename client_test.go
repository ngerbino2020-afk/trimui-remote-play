package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/netip"
	"testing"
	"time"
)

func TestPairingWithoutNetwork(t *testing.T) {
	if _, e := secureHTTP(time.Unix(0, 0)); e == nil {
		t.Fatal("bad clock accepted")
	}
	client, e := secureHTTP(time.Now())
	if e != nil || client == nil {
		t.Fatal(e)
	}
	if !trustedCM("cm1-test.steamserver.net:443") {
		t.Fatal("Steam endpoint rejected")
	}
	for _, host := range []string{"127.0.0.1:80", "x.steamserver.net.attacker.org:443", "wrong.org/x.steamserver.net:443", "@host.steamserver.net:80", "test.steamserver.net:0"} {
		if trustedCM(host) {
			t.Fatal("accepted unrelated endpoint")
		}
	}
	a := approval{id: 12, session: 100}
	payload, e := a.begin("0123")
	if e != nil {
		t.Fatal(e)
	}
	outer := parse(payload)
	request := parse(outer.bytes(3))
	if outer.number(2, 0) != 12 || len(request.bytes(3)) != 256 || bytes.Contains(payload, []byte("0123")) {
		t.Fatal("pairing packet")
	}
	pc, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	shared, e := pc.ECDH(a.private.PublicKey())
	if e != nil {
		t.Fatal(e)
	}
	secret := sha256.Sum256(shared)
	proof := wrap(secret[:], idBytes(a.id))
	masked := make([]byte, 32)
	subtle.XORBytes(masked, pc.PublicKey().Bytes(), a.mask[:])
	reply := message{}.n(1, 0).f(2, 234).b(3, masked).b(4, proof)
	d := a.verify(parse(reply))
	if d == nil || d.user != 234 || !bytes.Equal(d.key, secret[:]) {
		t.Fatal("approval")
	}
	prior := d.key
	d.forget()
	if !bytes.Equal(prior, make([]byte, 32)) || d.id != 0 {
		t.Fatal("forget")
	}
	a.id++
	if a.verify(parse(reply)) != nil || a.verify(parse(message{}.n(1, 0))) != nil {
		t.Fatal("wrong or missing device proof")
	}
}
func TestWire(t *testing.T) {
	full := envelope(32, 1, nil, message{}.s(4, "Example"))
	for i := 0; i < len(full); i++ {
		if typ, _ := unpack(full[:i]); typ != -1 {
			t.Fatal(i)
		}
	}
	k, f := unpack(full)
	if k != 1 || string(f.bytes(4)) != "Example" {
		t.Fatal("envelope")
	}
	if parse([]byte{0xff}) != nil || parse([]byte{0x0a, 255, 127}) != nil {
		t.Fatal("truncation")
	}
	key := make([]byte, 32)
	rand.Read(key)
	c := protection{key: key}
	sealed := c.seal([]byte("example"))
	if b, ok := c.open(sealed); !ok || string(b) != "example" {
		t.Fatal("control")
	}
	if _, ok := c.open(sealed); ok {
		t.Fatal("replay")
	}
	altered := c.seal([]byte("another"))
	altered[0] ^= 1
	if _, ok := c.open(altered); ok {
		t.Fatal("tampering")
	}
	q := packet{kind: reliable, channel: 1, id: 600, body: sealed}
	buf := q.marshal()
	if r, ok := decodePacket(buf); !ok || !bytes.Equal(r.body, sealed) || r.id != 600 {
		t.Fatal("packet")
	}
	buf[7] ^= 1
	if _, ok := decodePacket(buf); ok {
		t.Fatal("checksum")
	}
}
func TestOrderAndWrap(t *testing.T) {
	var w ordered
	var f fragments
	var got string
	emit := func(b []byte) { got += string(b) }
	w.accept(packet{kind: 5, id: 65534, body: []byte("a")}, emit)
	w.accept(packet{kind: 6, id: 0, body: []byte("c")}, emit)
	w.accept(packet{kind: 5, id: 65535, body: []byte("b"), fragments: 1}, emit)
	w.accept(packet{kind: 5, id: 65535, body: []byte("b")}, emit)
	if got != "abc" {
		t.Fatal(got)
	}
	f.accept(packet{kind: 3, id: 3, body: []byte("d"), fragments: 2}, emit)
	f.accept(packet{kind: 4, id: 5, body: []byte("f")}, emit)
	f.accept(packet{kind: 4, id: 4, body: []byte("e")}, emit)
	if got != "abcdef" {
		t.Fatal(got)
	}
}

type sink struct{ packets []packet }

func (s *sink) Write(b []byte) (int, error) {
	p, ok := decodePacket(b)
	if !ok {
		panic("bad outgoing packet")
	}
	s.packets = append(s.packets, p)
	return len(b), nil
}
func TestSyntheticSteamSession(t *testing.T) {
	var dst sink
	key := bytes.Repeat([]byte{21}, 16)
	l := link{conn: &dst, local: 13, auth: protection{key: key}, settings: profiles[0], pending: map[uint16]outstanding{}, io: newPipeline()}
	l.hid.enabled = true
	l.receive(packet{kind: connected, source: 18, target: 13})
	if l.phase != 1 || dst.packets[0].body[0] != 6 {
		t.Fatal("handshake")
	}
	pc := protection{key: key}
	var id uint16
	send := func(k byte, m message) {
		if k != 7 && k != 2 {
			m = pc.seal(m)
		}
		l.receive(packet{source: 18, target: 13, channel: 1, kind: 5, id: id, body: append([]byte{k}, m...)})
		id++
	}
	send(7, nil)
	send(2, message{}.n(1, 0))
	send(3, message{}.n(1, 1).n(2, 3).n(3, 4).n(4, 1))
	send(4, []byte{0x0a, 6, 0x10, 3, 0x18, 4, 0x28, 1})
	send(50, message{}.n(2, 3).n(3, 3))
	send(52, message{}.n(1, 4).n(2, 4))
	if l.err != nil || l.phase != 4 || l.videoChan != 4 || l.audioChan != 3 || !l.hid.announced {
		t.Fatal("negotiation", l.err)
	}
	send(106, message{}.b(1, message{}.n(1, 7).b(2, message{}.b(1, message{}.s(2, "sdl://0")))))
	send(106, message{}.b(1, message{}.b(11, nil)))
	if !l.hid.opened || !l.hid.started {
		t.Fatal("pad")
	}
	now := time.Now()
	gen, _ := l.io.current()
	if !l.io.presented(&frame{generation: gen, created: now}, now) {
		t.Fatal("presentation")
	}
	l.io.sample(pad{}, now)
	l.io.sample(pad{buttons: 7}, now)
	l.report(false)
	if l.hid.previous[16] != 7 {
		t.Fatal("input")
	}
	send(98, message{}.n(1, 4))
	if !l.io.locked.Load() {
		t.Fatal("lock")
	}
	send(129, nil)
	if l.err == nil {
		t.Fatal("quit ignored")
	}
}
func TestMedia(t *testing.T) {
	p := newPipeline()
	p.videoState(true, time.Now())
	var a assembler
	b := make([]byte, 20)
	b[0] = 1
	b[15] = 16 | 8 | 2 | 1
	b = append(b, 0, 0, 1)
	a.add(b, nil, p)
	if len(p.video) != 1 {
		t.Fatal("frame absent")
	}
	u := <-p.video
	if !u.key || !bytes.Equal(u.data, []byte{0, 0, 0, 1, 0, 0, 3, 1}) {
		t.Fatal(u.data)
	}
	b[15] = 8
	b[13] = 2
	a.add(b, nil, p)
	if !p.needKey.Load() || len(p.video) != 0 {
		t.Fatal("gap")
	}
	x, y := fit(640, 480)
	if x != 960 || y != 720 {
		t.Fatal("fit")
	}
	for i := 0; i < 10; i++ {
		p.queue(u)
	}
	if len(p.video) != 4 || p.skipped.Load() == 0 {
		t.Fatal("bounded queue")
	}
	pcm := stereoTest()
	if pcm[201] != 0 || pcm[200] == 0 || pcm[48200] != 0 || pcm[48201] == 0 {
		t.Fatal("channel isolation")
	}
}
func TestLocalOnly(t *testing.T) {
	for _, s := range []string{"8.8.8.8", "127.0.0.1", "255.255.255.255", "169.254.1.2", "::1"} {
		if lanIP(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	if !lanIP(netip.MustParseAddr("192.168.0.2")) {
		t.Fatal("lan")
	}
	c := defaults()
	if !c.valid() {
		t.Fatal("defaults")
	}
	b, _ := json.Marshal(c)
	for _, text := range []string{"pin", "secret", "address", "host", "steamid"} {
		if bytes.Contains(bytes.ToLower(b), []byte(text)) {
			t.Fatal("preferences leak")
		}
	}
	c.Buttons[1] = 0
	if c.valid() {
		t.Fatal("duplicate")
	}
	gp, held := new(escapeGesture).filter(pad{buttons: chord | 2}, uint32(chord|2), time.Now())
	if !held || gp.buttons != 0 {
		t.Fatal("chord")
	}
	a := app{config: defaults()}
	a.set(choose)
	if len(a.ui(pad{}).list) != 2 {
		t.Fatal("empty hosts")
	}
	a.hosts = []host{{name: "A"}, {name: "B"}}
	a.action(down, 0)
	if a.selected != 1 || a.cancel != nil {
		t.Fatal("implicit connection")
	}
	a.start(searching, func(ctx context.Context) result { <-ctx.Done(); return result{} })
	a.finish(true)
	if a.page != home || a.cancel != nil {
		t.Fatal("cancel")
	}
}
