package main

import (
	"errors"
	"io"
	"sync"
	"time"
	"unsafe"
)

// Only bounded media travels through the pipes. No session, PIN or socket is
// shared. A compromised decoder must not control allocation sizes in the UI.
const (
	opusRequest  = 1
	videoRequest = 2
	maxSamples   = 5760 * 2
)

var workerFailure = errors.New("Decoder stopped or timed out")

type bridge struct {
	mu     sync.Mutex
	input  io.WriteCloser
	output io.ReadCloser
	kill   func()
	wait   func()
	failed bool
}

func (b *bridge) close() {
	b.input.Close()
	b.output.Close()
	b.kill()
	b.wait()
}
func (b *bridge) exchange(kind byte, data []byte) (*frame, []int16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failed {
		return nil, nil, workerFailure
	}
	timer := time.AfterFunc(2*time.Second, b.kill)
	defer timer.Stop()
	b.failed = true
	var header [5]byte
	header[0] = kind
	le.PutUint32(header[1:], uint32(len(data)))
	if _, err := b.input.Write(header[:]); err != nil {
		return nil, nil, workerFailure
	}
	if _, err := b.input.Write(data); err != nil {
		return nil, nil, workerFailure
	}
	if _, err := io.ReadFull(b.output, header[:]); err != nil {
		return nil, nil, workerFailure
	}
	x, y := int(le.Uint16(header[1:])), int(le.Uint16(header[3:]))
	switch header[0] {
	case 0:
		b.failed = false
		return nil, nil, nil
	case 3:
		b.failed = false
		return nil, nil, malformed
	case opusRequest:
		if kind != opusRequest || x <= 0 || x > maxSamples || x%2 != 0 || y != 0 {
			return nil, nil, workerFailure
		}
		samples := make([]int16, x)
		if _, err := io.ReadFull(b.output, pcmBytes(samples)); err != nil {
			return nil, nil, workerFailure
		}
		b.failed = false
		return nil, samples, nil
	case videoRequest:
		if kind != videoRequest || x < 2 || x > 1920 || y < 2 || y > 1088 || x%2 != 0 || y%2 != 0 {
			return nil, nil, workerFailure
		}
		buf := make([]byte, x*y*3/2)
		if _, err := io.ReadFull(b.output, buf); err != nil {
			return nil, nil, workerFailure
		}
		f := &frame{w: x, h: y, planes: [3][]byte{buf[:x*y], buf[x*y : x*y*5/4], buf[x*y*5/4:]}}
		b.failed = false
		return f, nil, nil
	}
	return nil, nil, workerFailure
}
func pcmBytes(p []int16) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(p))), len(p)*2)
}
func (b *bridge) decodeVideo(data []byte) (*frame, error) {
	f, _, err := b.exchange(videoRequest, data)
	return f, err
}
func (b *bridge) decodeAudio(data []byte) []int16 {
	_, pcm, _ := b.exchange(opusRequest, data)
	return pcm
}
func serveCodec(r io.Reader, w io.Writer, c codecs) error {
	var buf []byte
	for {
		var h [5]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return err
		}
		n := int(le.Uint32(h[1:]))
		if n <= 0 || n > maxFrame || (h[0] == opusRequest && n > 4096) {
			return malformed
		}
		if cap(buf) < n {
			buf = make([]byte, n)
		}
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			return err
		}
		var parts [3][]byte
		switch h[0] {
		case videoRequest:
			f, err := c.decodeVideo(buf[:n])
			if err != nil {
				h[0] = 3
			} else if f == nil {
				h[0] = 0
			} else {
				le.PutUint16(h[1:], uint16(f.w))
				le.PutUint16(h[3:], uint16(f.h))
				parts = f.planes
			}
		case opusRequest:
			p := c.decodeAudio(buf[:n])
			if len(p) == 0 {
				h[0] = 0
			} else {
				le.PutUint32(h[1:], uint32(len(p)))
				parts[0] = pcmBytes(p)
			}
		default:
			return malformed
		}
		if _, err := w.Write(h[:]); err != nil {
			return err
		}
		for _, part := range parts {
			if len(part) > 0 {
				if _, err := w.Write(part); err != nil {
					return err
				}
			}
		}
	}
}
