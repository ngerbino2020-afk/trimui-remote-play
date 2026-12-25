package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

const steamPort = 27036

type host struct {
	name string
	ip   netip.Addr
}
type profile struct{ Width, Height, Kbps int }

var profiles = []profile{{640, 360, 3000}, {960, 540, 5000}, {1280, 720, 8000}}
var noNetwork = errors.New("Check Wi-Fi and enable Steam Remote Play")

func lanIP(ip netip.Addr) bool { return ip.Is4() && ip.IsPrivate() }
func openLAN(fixed bool) (datagrams, error) {
	if fixed {
		c, e := net.ListenUDP("udp4", &net.UDPAddr{Port: steamPort})
		if e == nil {
			return c, nil
		}
	}
	c, e := net.ListenUDP("udp4", nil)
	if e != nil {
		return nil, noNetwork
	}
	return c, nil
}
func broadcast(c datagrams, id, seq uint64) {
	data := envelope(id, 0, nil, message{}.n(1, seq))
	c.WriteToUDPAddrPort(data, netip.MustParseAddrPort("255.255.255.255:27036"))
}
func label(b []byte) string {
	var s strings.Builder
	for _, c := range b {
		if c >= 32 && c <= 126 {
			s.WriteByte(c)
		}
		if s.Len() == 26 {
			break
		}
	}
	if strings.TrimSpace(s.String()) == "" {
		return "Steam PC"
	}
	return s.String()
}
func discover(ctx context.Context, network network, d *device) ([]host, error) {
	c, e := network.listen(false)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	hosts := []host{}
	seen := map[netip.Addr]bool{}
	start := time.Now()
	next := start
	var buf [4096]byte
	for time.Since(start) < 3*time.Second && len(hosts) < 8 {
		if ctx.Err() != nil {
			return nil, expired
		}
		if !time.Now().Before(next) {
			broadcast(c, d.id, 1)
			next = time.Now().Add(time.Second)
		}
		c.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
		n, src, e := c.ReadFromUDPAddrPort(buf[:])
		if e != nil {
			if timeout(e) {
				continue
			}
			return nil, noNetwork
		}
		ip := src.Addr()
		if !lanIP(ip) || seen[ip] {
			continue
		}
		kind, f := unpack(buf[:n])
		if kind != 1 || !network.local(ip) {
			continue
		}
		hosts = append(hosts, host{label(f.bytes(4)), ip})
		seen[ip] = true
	}
	return hosts, nil
}
func timeout(e error) bool { var x net.Error; return errors.As(e, &x) && x.Timeout() }

type grant struct {
	target netip.AddrPort
	key    []byte
}

func streamRequest(d *device, p profile, id uint64) message {
	return message{}.n(1, id).n(2, uint64(p.Width)).n(3, uint64(p.Height)).n(4, 2).s(5, "1.4.2.321").n(6, 1).b(7, wrap(d.key, idBytes(d.id))).n(9, 1).n(10, 1).n(11, 1).n(14, 1).n(16, 1).n(17, 1).n(20, 2).n(21, 30).n(22, 1)
}
func refusal(result uint64) error {
	reasons := []string{"", "Pair this handheld again", "Unlock the PC, then retry", "Steam could not start the stream", "The PC is busy", "A stream is already running", "Cancelled on the PC", "Check Steam streaming drivers", "Enable Remote Play in Steam", "Stop broadcasting on the PC", "Exit SteamVR on the PC", "The PC requires a PIN", "Transport unavailable", "PC is invisible"}
	if result > 0 && result < uint64(len(reasons)) {
		return errors.New(reasons[result])
	}
	return errors.New("Steam declined the stream")
}
func authorize(ctx context.Context, network network, d *device, h host, p profile) (grant, error) {
	if !lanIP(h.ip) || len(d.key) != 32 {
		return grant{}, malformed
	}
	if !network.local(h.ip) {
		return grant{}, errors.New("PC must be on your local subnet")
	}
	c, e := network.listen(true)
	if e != nil {
		return grant{}, e
	}
	defer c.Close()
	dest := netip.AddrPortFrom(h.ip, steamPort)
	request := random64()&0x7fffffff | 1
	offer := streamRequest(d, p, request)
	stop := time.Now().Add(30 * time.Second)
	var retry time.Time
	var buf [4096]byte
	for time.Now().Before(stop) {
		if ctx.Err() != nil {
			return grant{}, expired
		}
		if time.Now().After(retry) {
			if _, e = c.WriteToUDPAddrPort(d.packet(5, offer), dest); e != nil {
				return grant{}, noNetwork
			}
			retry = time.Now().Add(5 * time.Second)
		}
		c.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		n, from, e := c.ReadFromUDPAddrPort(buf[:])
		if e != nil {
			if timeout(e) {
				continue
			}
			return grant{}, noNetwork
		}
		if from != dest {
			continue
		}
		typ, r := unpack(buf[:n])
		switch typ {
		case 7:
			challenge := r.bytes(1)
			if r.number(2, 0) != request || len(challenge) == 0 || len(challenge) > 256 {
				continue
			}
			_, e = c.WriteToUDPAddrPort(d.packet(8, message{}.b(1, wrap(d.key, challenge)).n(2, request)), dest)
			if e != nil {
				return grant{}, noNetwork
			}
			retry = stop
		case 13:
			if r.number(1, 0) == request {
				retry = stop
			}
		case 6:
			if r.number(1, 0) != request {
				continue
			}
			if v := r.number(2, 99); v != 0 {
				return grant{}, refusal(v)
			}
			if r.number(6, 1) != 1 || len(r.bytes(7)) > 0 {
				return grant{}, errors.New("Only direct UDP streaming is supported")
			}
			port := r.number(3, 0)
			if port < 1024 || port > 65535 || len(r.bytes(4)) > 256 {
				return grant{}, malformed
			}
			key := unwrap(d.key, r.bytes(4))
			if len(key) != 16 && len(key) != 32 {
				return grant{}, malformed
			}
			return grant{netip.AddrPortFrom(h.ip, uint16(port)), key}, nil
		}
	}
	return grant{}, errors.New("PC did not reply. Check Steam and Wi-Fi.")
}
