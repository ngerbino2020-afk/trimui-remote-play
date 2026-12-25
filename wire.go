package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"google.golang.org/protobuf/encoding/protowire"
)

// Only the protobuf wire types used on the Remote Play connection are accepted.
// Length-delimited fields borrow the incoming datagram until dispatch returns.
type message []byte
type field struct {
	tag     int
	num     uint64
	data    []byte
	isBytes bool
}
type fields []field

var le = binary.LittleEndian
var malformed = errors.New("Unexpected message from peer")

func (m message) n(k int, x uint64) message {
	return protowire.AppendVarint(protowire.AppendTag(m, protowire.Number(k), 0), x)
}
func (m message) f(k int, x uint64) message {
	return protowire.AppendFixed64(protowire.AppendTag(m, protowire.Number(k), 1), x)
}
func (m message) b(k int, x []byte) message {
	return protowire.AppendBytes(protowire.AppendTag(m, protowire.Number(k), 2), x)
}
func (m message) s(k int, x string) message { return m.b(k, []byte(x)) }
func parse(p []byte) fields {
	out := make(fields, 0, 5)
	for len(p) > 0 {
		k, t, l := protowire.ConsumeTag(p)
		if l < 1 || !k.IsValid() || len(out) >= 256 {
			return nil
		}
		p = p[l:]
		x := field{tag: int(k)}
		switch t {
		case 0:
			x.num, l = protowire.ConsumeVarint(p)
		case 1:
			x.num, l = protowire.ConsumeFixed64(p)
		case 2:
			x.data, l = protowire.ConsumeBytes(p)
			x.isBytes = true
		case 5:
			var v uint32
			v, l = protowire.ConsumeFixed32(p)
			x.num = uint64(v)
		default:
			return nil
		}
		if l < 1 {
			return nil
		}
		p = p[l:]
		out = append(out, x)
	}
	return out
}
func (p fields) number(k int, fallback uint64) uint64 {
	for _, x := range p {
		if x.tag == k && !x.isBytes {
			return x.num
		}
	}
	return fallback
}
func (p fields) bytes(k int) []byte {
	for _, x := range p {
		if x.tag == k && x.isBytes {
			return x.data
		}
	}
	return nil
}
func (p fields) contains(k int, v uint64) bool {
	for _, x := range p {
		if x.tag != k {
			continue
		}
		if !x.isBytes && x.num == v {
			return true
		}
		for buf := x.data; len(buf) > 0; {
			u, n := protowire.ConsumeVarint(buf)
			if n < 1 {
				break
			}
			if u == v {
				return true
			}
			buf = buf[n:]
		}
	}
	return false
}

var prefix = []byte{255, 255, 255, 255, 33, 76, 95, 160}

func envelope(id, kind uint64, token, payload []byte) []byte {
	h := message{}.n(1, id).n(2, kind)
	if token != nil {
		h = h.b(5, token)
	}
	p := append(le.AppendUint32(bytes.Clone(prefix), uint32(len(h))), h...)
	return append(le.AppendUint32(p, uint32(len(payload))), payload...)
}
func unpack(p []byte) (int, fields) {
	if len(p) < 16 || !bytes.HasPrefix(p, prefix) {
		return -1, nil
	}
	end := 12 + int(le.Uint32(p[8:]))
	if end+4 > len(p) || int(le.Uint32(p[end:])) != len(p)-end-4 {
		return -1, nil
	}
	hdr := parse(p[12:end])
	payload := parse(p[end+4:])
	if hdr == nil || payload == nil {
		return -1, nil
	}
	return int(hdr.number(2, 0)), payload
}
func random64() uint64 {
	var b [8]byte
	for le.Uint64(b[:]) == 0 {
		rand.Read(b[:])
	}
	return le.Uint64(b[:])
}
func idBytes(x uint64) []byte { return le.AppendUint64(nil, x) }

// The legacy HMAC and CBC formats are fixed by Steam's protocol.
// They are confined to this adapter, never used as a local storage format.
func padEncrypt(c cipher.Block, iv, plain []byte) []byte {
	n := 16 - len(plain)%16
	buf := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(n)}, n)...)
	cipher.NewCBCEncrypter(c, iv).CryptBlocks(buf, buf)
	return buf
}
func decrypt(c cipher.Block, iv, p []byte) []byte {
	if len(iv) != 16 || len(p) == 0 || len(p)%16 != 0 {
		return nil
	}
	b := make([]byte, len(p))
	cipher.NewCBCDecrypter(c, iv).CryptBlocks(b, p)
	n := int(b[len(b)-1])
	ok := subtle.ConstantTimeLessOrEq(1, n) & subtle.ConstantTimeLessOrEq(n, 16)
	for i := 1; i <= 16; i++ {
		ok &= subtle.ConstantTimeSelect(subtle.ConstantTimeLessOrEq(i, n), subtle.ConstantTimeByteEq(b[len(b)-i], byte(n)), 1)
	}
	if ok == 0 {
		clear(b)
		return nil
	}
	return b[:len(b)-n]
}
func wrap(key, plain []byte) []byte {
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	var iv, out [16]byte
	rand.Read(iv[:])
	c.Encrypt(out[:], iv[:])
	return append(out[:], padEncrypt(c, iv[:], plain)...)
}
func unwrap(key, packet []byte) []byte {
	c, err := aes.NewCipher(key)
	if err != nil || len(packet) < 32 {
		return nil
	}
	var iv [16]byte
	c.Decrypt(iv[:], packet[:16])
	return decrypt(c, iv[:], packet[16:])
}
func controlMAC(key, p []byte) []byte { h := hmac.New(md5.New, key); h.Write(p); return h.Sum(nil) }

type protection struct {
	key    []byte
	tx, rx uint64
}

func (c *protection) seal(p []byte) []byte {
	body := append(idBytes(c.tx), p...)
	c.tx++
	iv := controlMAC(c.key, body)
	block, _ := aes.NewCipher(c.key)
	return append(iv, padEncrypt(block, iv, body)...)
}
func (c *protection) open(p []byte) ([]byte, bool) {
	if len(p) < 32 || len(p) > 65552 {
		return nil, false
	}
	block, e := aes.NewCipher(c.key)
	if e != nil {
		return nil, false
	}
	body := decrypt(block, p[:16], p[16:])
	if len(body) < 8 || !hmac.Equal(controlMAC(c.key, body), p[:16]) {
		return nil, false
	}
	seq := le.Uint64(body)
	if seq < c.rx || seq == ^uint64(0) {
		return nil, false
	}
	c.rx = seq + 1
	return body[8:], true
}
func sessionProof(key []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("Steam In-Home Streaming"))
	return h.Sum(nil)
}
