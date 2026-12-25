package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"net/netip"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Hand-written field bytes follow the discovery and Remote Play message
// schemas. This is a local compatibility check, not a live host recording.
type mockService struct {
	calls int
	reply []byte
}

func (s *mockService) CloseNow() error { return nil }
func (s *mockService) Write(_ context.Context, _ websocket.MessageType, b []byte) error {
	s.calls++
	switch s.calls {
	case 1:
		if !bytes.Equal(b, []byte{0x0a, 0}) {
			return malformed
		}
		s.reply = []byte{0x12, 11, 9, 77, 0, 0, 0, 0, 0, 0, 0, 16, 1}
	case 2:
		if !bytes.Equal(b, []byte{0x12, 9, 9, 77, 0, 0, 0, 0, 0, 0, 0}) {
			return malformed
		}
		s.reply = []byte{0x1a, 2, 8, 42}
	case 3:
		ticket := parse(parse(b).bytes(3))
		id := ticket.number(2, 0)
		masked := parse(ticket.bytes(3)).bytes(4)
		if len(masked) != 32 || id == 0 {
			return malformed
		}
		mask := sha256.Sum256([]byte("0042"))
		var pub [32]byte
		for i := range mask {
			pub[i] = masked[i] ^ mask[i]
		}
		peer, err := ecdh.X25519().NewPublicKey(pub[:])
		if err != nil {
			return err
		}
		own, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		shared, err := own.ECDH(peer)
		if err != nil {
			return err
		}
		secret := sha256.Sum256(shared)
		resp := own.PublicKey().Bytes()
		for i := range resp {
			resp[i] ^= mask[i]
		}
		proof := wrap(secret[:], binary.LittleEndian.AppendUint64(nil, id))
		body := append([]byte{8, 0, 16, 73, 26, 32}, resp...)
		body = append(body, 34, 32)
		body = append(body, proof...)
		packet := fixture(4, body)
		s.reply = append([]byte{50, byte(len(packet) + 2), 10, byte(len(packet))}, packet...)
	}
	return nil
}
func (s *mockService) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if s.reply != nil {
		b := s.reply
		s.reply = nil
		return websocket.MessageBinary, b, nil
	}
	<-ctx.Done()
	return 0, nil, ctx.Err()
}
func fixture(kind byte, payload []byte) []byte {
	return append([]byte{255, 255, 255, 255, 33, 76, 95, 160, 4, 0, 0, 0, 8, 11, 16, kind, byte(len(payload)), 0, 0, 0}, payload...)
}

type fakeSocket struct {
	closed    chan struct{}
	reply     []byte
	peer      netip.AddrPort
	request   []byte
	transport byte
	key       []byte
}

func (f *fakeSocket) Close() error                    { close(f.closed); return nil }
func (f *fakeSocket) SetReadDeadline(time.Time) error { return nil }
func (f *fakeSocket) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	if f.reply == nil {
		<-f.closed
		return 0, f.peer, io.EOF
	}
	n := copy(b, f.reply)
	f.reply = nil
	return n, f.peer, nil
}
func (f *fakeSocket) WriteToUDPAddrPort(b []byte, addr netip.AddrPort) (int, error) {
	if addr != f.peer {
		return len(b), nil
	}
	kind, req := unpack(b)
	if kind != 5 {
		return 0, malformed
	}
	f.request = b
	id := req.number(1, 0)
	key := wrap(f.key, bytes.Repeat([]byte{8}, 16))
	// Response fields 1, 2, 3, 4 and 6. Port 32000.
	p := binary.AppendUvarint([]byte{8}, id)
	p = append(p, 16, 0, 24, 128, 250, 1, 34, byte(len(key)))
	p = append(p, key...)
	p = append(p, 48, f.transport)
	f.reply = fixture(6, p)
	return len(b), nil
}
func TestOfflinePairAndAuthorize(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ws := new(mockService)
	f := &fakeSocket{closed: make(chan struct{})}
	net := network{service: func(context.Context) (service, error) { return ws, nil }, listen: func(bool) (datagrams, error) { return f, nil }, local: func(netip.Addr) bool { return true }}
	var pin string
	d, e := pair(ctx, net, func(s string) { pin = s })
	if e != nil || d == nil || pin != "0042" || d.user != 73 || ws.calls != 4 {
		t.Fatal("mock pair", e)
	}
	defer d.forget()
	for _, mode := range []byte{1, 5} {
		f = &fakeSocket{closed: make(chan struct{}), peer: netip.MustParseAddrPort("192.168.1.25:27036"), key: d.key, transport: mode}
		g, e := authorize(ctx, net, d, host{ip: f.peer.Addr()}, profiles[0])
		if mode == 1 {
			if e != nil || g.target.Port() != 32000 || !bytes.Equal(g.key, bytes.Repeat([]byte{8}, 16)) {
				t.Fatal("grant", e)
			}
		} else if e == nil {
			t.Fatal("SNS was accepted")
		}
		_, req := unpack(f.request)
		if !req.contains(14, 1) || req.contains(14, 5) || req.number(2, 0) != 640 || req.number(3, 0) != 360 || req.number(21, 0) != 30 {
			t.Fatal("request")
		}
	}
}

type mockStream struct {
	packets      [][]byte
	writes       int
	disconnected bool
}

func (m *mockStream) SetReadDeadline(time.Time) error { return nil }
func (m *mockStream) SetReadBuffer(int) error         { return nil }
func (m *mockStream) Close() error                    { return nil }
func (m *mockStream) Write(b []byte) (int, error) {
	m.writes++
	if b[0] == 0x89 {
		m.disconnected = true
	}
	if m.writes == 1 {
		if b[0] != 0x81 || !bytes.Equal(b[13:17], []byte{199, 61, 143, 60}) {
			return 0, malformed
		}
		for i, p := range m.packets {
			p[3] = b[2]
			m.packets[i] = binary.LittleEndian.AppendUint32(p, crc32.Checksum(p, crc32.MakeTable(crc32.Castagnoli)))
		}
	}
	return len(b), nil
}
func (m *mockStream) Read(buf []byte) (int, error) {
	if len(m.packets) == 0 {
		return 0, io.EOF
	}
	b := m.packets[0]
	m.packets = m.packets[1:]
	return copy(buf, b), nil
}
func TestOfflineStreamLoop(t *testing.T) {
	m := mockStream{packets: [][]byte{{130, 0, 29, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}}}
	key := bytes.Repeat([]byte{18}, 16)
	server := protection{key: key}
	control := func(k byte, p []byte) {
		id := byte(len(m.packets) - 1)
		if k != 2 && k != 7 {
			p = server.seal(p)
		}
		m.packets = append(m.packets, append([]byte{133, 0, 29, 0, 1, 0, 0, id, 0, 0, 0, 0, 0, k}, p...))
	}
	control(7, []byte{10, 0})
	control(2, []byte{8, 0})
	control(3, []byte{8, 1, 16, 3, 24, 4, 32, 1})
	control(4, []byte{10, 8, 8, 1, 16, 3, 24, 4, 40, 1})
	control(50, []byte{16, 3, 24, 3, 40, 128, 247, 2, 48, 2})
	control(52, []byte{8, 4, 16, 4, 32, 160, 1, 40, 96})
	data := []byte{131, 0, 29, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 24, 0, 0, 0, 0}
	m.packets = append(m.packets, append(data, redIDR...), []byte{137, 0, 29, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	pipe := newPipeline()
	net := network{local: func(netip.Addr) bool { return true }, dial: func(netip.AddrPort) (sessionSocket, error) { return &m, nil }}
	err := stream(context.Background(), net, grant{netip.MustParseAddrPort("192.168.1.25:32000"), key}, 12, profiles[0], pipe)
	if err == nil || errors.Is(err, noNetwork) || !m.disconnected || !pipe.connected.Load() || len(pipe.video) != 1 {
		t.Fatal("session", err)
	}
	if !bytes.Equal((<-pipe.video).data, redIDR) || !bytes.Equal(key, make([]byte, 16)) {
		t.Fatal("frame or cleanup")
	}
}
