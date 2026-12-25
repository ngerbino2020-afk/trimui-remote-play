package main

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

//go:embed roots.pem
var roots []byte

// Steam public-universe service key (public protocol data).
const publicDER = "MIIBIDANBgkqhkiG9w0BAQEFAAOCAQ0AMIIBCAKCAQEAx7iQLqQkm17hJPpGiOpb/QJHtQpiKk2pm1zomiuqs3S4bwOroZ+mX9yGys5GpE61q0IaadEDeMO4ZyPfwjlb6kqznauRJ2Hj40OrmCSwRW5X2rre/aTRwcerKF5kfbEYi8z47+WKdZXM3TGEXAz3W4q0snB9IY721GoRXQhfzHVKdcUN2NAYk2z16WQsZkVjfsO1CUgRuc7tsX0jR4HOVEXC3bOKeHyVhRIWfXovPzR5rCchqt2YEZ7oMvMhxinGVyQ0okL1r/UTB87aCCMu9WRg1PGRyPSISj4qFDYXEAxDz1WtH8fHBSB9hoaXzJsj3u1GB2MvfqVNSYmDPckg5wIBEQ=="
const directory = "https://api.steampowered.com/ISteamDirectory/GetCMListForConnect/v1/?cellid=0&cmtype=websockets"
const deviceName = "TrimUI Smart Pro"

var serviceError = errors.New("Steam unavailable. Check Wi-Fi, clock and TLS.")
var expired = errors.New("Pairing expired or cancelled")

func secureHTTP(now time.Time) (*http.Client, error) {
	if now.Before(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		return nil, errors.New("Set the handheld date and time before pairing")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(roots) {
		return nil, serviceError
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}, DialContext: (&net.Dialer{Timeout: 6 * time.Second}).DialContext, TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 8 * time.Second, MaxResponseHeaderBytes: 32768, DisableKeepAlives: true}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
func trustedCM(endpoint string) bool {
	host, port, e := net.SplitHostPort(endpoint)
	if e != nil {
		return false
	}
	n, e := strconv.Atoi(port)
	if e != nil || n <= 0 || n > 65535 || strconv.Itoa(n) != port {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return strings.HasSuffix(host, ".steamserver.net") || strings.HasSuffix(host, ".steampowered.com") || strings.HasSuffix(host, ".steamcontent.com")
}
func openService(ctx context.Context) (service, error) {
	client, e := secureHTTP(time.Now())
	if e != nil {
		return nil, e
	}
	fetch, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(fetch, "GET", directory, nil)
	resp, e := client.Do(r)
	if e != nil {
		return nil, serviceError
	}
	defer resp.Body.Close()
	var result struct {
		Response struct {
			Serverlist []struct{ Endpoint, Type string }
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil {
		return nil, serviceError
	}
	tries := 0
	for _, entry := range result.Response.Serverlist {
		if entry.Type != "websockets" || !trustedCM(entry.Endpoint) {
			continue
		}
		timeout, done := context.WithTimeout(ctx, 8*time.Second)
		ws, _, err := websocket.Dial(timeout, "wss://"+entry.Endpoint+"/remoteplay/", &websocket.DialOptions{HTTPClient: client})
		done()
		if err == nil {
			ws.SetReadLimit(128 << 10)
			return ws, nil
		}
		tries++
		if tries >= 5 || ctx.Err() != nil {
			break
		}
	}
	return nil, serviceError
}
func wsSend(ctx context.Context, ws service, k int, p message) error {
	send, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if ws.Write(send, websocket.MessageBinary, message{}.b(k, p)) != nil {
		return serviceError
	}
	return nil
}
func exchange(ctx context.Context, ws service, k int, p message) (fields, error) {
	timeout, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := wsSend(timeout, ws, k, p); err != nil {
		return nil, err
	}
	for {
		t, b, e := ws.Read(timeout)
		if e != nil || t != websocket.MessageBinary {
			return nil, serviceError
		}
		f := parse(b)
		if f == nil || f.number(1, 1) != 1 {
			return nil, serviceError
		}
		if data := f.bytes(k + 1); data != nil {
			return parse(data), nil
		}
	}
}

// Authorization has no disk representation. Only the UI owns a successful device.
type device struct {
	id, user uint64
	key      []byte
}

func (d *device) forget() {
	if d != nil {
		clear(d.key)
		*d = device{}
	}
}
func (d *device) packet(kind uint64, body message) []byte {
	return envelope(d.id, kind, wrap(d.key, idBytes(d.id)), body)
}

type approval struct {
	id, session uint64
	private     *ecdh.PrivateKey
	mask        [32]byte
}

func (a *approval) begin(pin string) (message, error) {
	der, e := base64.StdEncoding.DecodeString(publicDER)
	if e != nil {
		return nil, malformed
	}
	key, e := x509.ParsePKIXPublicKey(der)
	if e != nil {
		return nil, malformed
	}
	a.private, e = ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		return nil, malformed
	}
	a.mask = sha256.Sum256([]byte(pin))
	masked := make([]byte, 32)
	subtle.XORBytes(masked, a.private.PublicKey().Bytes(), a.mask[:])
	tmp := make([]byte, 32)
	defer clear(tmp)
	tmp[0] = 1
	rand.Read(tmp[1:])
	ticket := message{}.s(1, pin).n(2, a.id).b(3, tmp).n(5, 0).s(6, deviceName).s(7, deviceName).s(8, "").n(9, 0)
	defer clear(ticket)
	// The public service requires its existing OAEP hash.
	locked, e := rsa.EncryptOAEP(sha1.New(), rand.Reader, key.(*rsa.PublicKey), ticket, nil)
	if e != nil {
		return nil, malformed
	}
	request := message{}.b(1, wrap(tmp, idBytes(a.id))).s(2, deviceName).b(3, locked).b(4, masked).n(5, 1)
	return message{}.f(1, a.session).f(2, a.id).b(3, request), nil
}
func (a *approval) verify(p fields) *device {
	if len(p.bytes(3)) != 32 || len(p.bytes(4)) != 32 || p.number(1, 99) != 0 {
		return nil
	}
	raw := make([]byte, 32)
	subtle.XORBytes(raw, p.bytes(3), a.mask[:])
	peer, e := ecdh.X25519().NewPublicKey(raw)
	if e != nil {
		return nil
	}
	shared, e := a.private.ECDH(peer)
	if e != nil {
		return nil
	}
	defer clear(shared)
	k := sha256.Sum256(shared)
	if subtle.ConstantTimeCompare(unwrap(k[:], p.bytes(4)), idBytes(a.id)) != 1 {
		clear(k[:])
		return nil
	}
	return &device{a.id, p.number(2, 0), k[:]}
}

type pairReply struct {
	data []byte
	from netip.AddrPort
	err  error
}

func pair(parent context.Context, network network, display func(string)) (*device, error) {
	ctx, cancel := context.WithTimeout(parent, 11*time.Minute)
	defer cancel()
	ws, e := network.service(ctx)
	if e != nil {
		return nil, e
	}
	defer ws.CloseNow()
	f, e := exchange(ctx, ws, 1, nil)
	if e != nil {
		return nil, e
	}
	sid := f.number(1, 0)
	if sid == 0 || f.number(2, 1) != 1 {
		return nil, malformed
	}
	f, e = exchange(ctx, ws, 2, message{}.f(1, sid))
	if e != nil {
		return nil, e
	}
	code := f.number(1, 10000)
	if code > 9999 {
		return nil, malformed
	}
	pin := fmt.Sprintf("%04d", code)
	a := approval{id: random64(), session: sid}
	defer clear(a.mask[:])
	payload, e := a.begin(pin)
	if e != nil {
		return nil, e
	}
	conn, e := network.listen(true)
	if e != nil {
		return nil, e
	}
	if e = wsSend(ctx, ws, 3, payload); e != nil {
		conn.Close()
		return nil, e
	}
	reply := make(chan pairReply, 8)
	var stopped = make(chan struct{}, 2)
	defer func() { cancel(); conn.Close(); ws.CloseNow(); <-stopped; <-stopped }()
	notify := func(r pairReply) {
		select {
		case reply <- r:
		case <-ctx.Done():
		}
	}
	go func() {
		defer func() { stopped <- struct{}{} }()
		for {
			kind, data, e := ws.Read(ctx)
			if e != nil || kind != websocket.MessageBinary {
				notify(pairReply{err: serviceError})
				return
			}
			m := parse(data)
			if m == nil || m.number(1, 1) != 1 {
				notify(pairReply{err: serviceError})
				return
			}
			for _, x := range parse(m.bytes(6)) {
				if x.tag == 1 && x.isBytes {
					notify(pairReply{data: x.data})
				}
			}
		}
	}()
	go func() {
		defer func() { stopped <- struct{}{} }()
		for {
			buf := make([]byte, 2048)
			n, src, e := conn.ReadFromUDPAddrPort(buf)
			if e != nil {
				return
			}
			if lanIP(src.Addr()) && src.Port() != 0 {
				notify(pairReply{data: buf[:n], from: src})
			}
		}
	}()
	display(pin)
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	seq := uint64(1)
	broadcast(conn, a.id, seq)
	for {
		select {
		case <-ctx.Done():
			return nil, expired
		case <-timer.C:
			return nil, expired
		case <-tick.C:
			seq++
			broadcast(conn, a.id, seq)
		case r := <-reply:
			if r.err != nil {
				return nil, r.err
			}
			kind, msg := unpack(r.data)
			if kind != 4 {
				continue
			}
			d := a.verify(msg)
			if d == nil {
				if !r.from.IsValid() {
					return nil, errors.New("Pairing denied or missing PC confirmation")
				}
				continue
			}
			if r.from.IsValid() && !network.local(r.from.Addr()) {
				d.forget()
				continue
			}
			ack := d.packet(14, message{}.n(1, 0))
			if r.from.IsValid() {
				_, e = conn.WriteToUDPAddrPort(ack, r.from)
			} else {
				e = wsSend(ctx, ws, 7, message{}.f(1, sid).f(2, d.user).b(4, ack))
			}
			if e != nil || ctx.Err() != nil {
				d.forget()
				return nil, expired
			}
			return d, nil
		}
	}
}
