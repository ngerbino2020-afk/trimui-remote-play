package main

import (
	"context"
	"crypto/aes"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

type frame struct {
	w, h   int
	planes [3][]byte
}
type unit struct {
	created time.Time
	data    []byte
	key     bool
}
type pipeline struct {
	audio                      chan []byte
	video                      chan unit
	failure                    chan error
	needKey, connected, locked atomic.Bool
	lastPicture                atomic.Int64
	decoded, skipped           atomic.Uint64
	picture                    atomic.Pointer[frame]
	pad                        atomic.Pointer[pad]
	rumble                     atomic.Pointer[buzz]
}

func newPipeline() *pipeline {
	p := &pipeline{audio: make(chan []byte, 6), video: make(chan unit, 4), failure: make(chan error, 1)}
	p.pad.Store(&pad{})
	return p
}
func (p *pipeline) enqueueAudio(b []byte) {
	if len(b) == 0 || len(b) > 4096 {
		return
	}
	select {
	case p.audio <- append([]byte{}, b...):
	default:
	}
}
func (p *pipeline) queue(u unit) bool {
	select {
	case p.video <- u:
		return true
	default:
		p.skipped.Add(1)
		p.needKey.Store(true)
		return false
	}
}

type assembler struct {
	synced, started, key bool
	id, next             uint16
	data                 []byte
}

func (a *assembler) reset(p *pipeline) { *a = assembler{}; p.needKey.Store(true); p.skipped.Add(1) }
func (a *assembler) add(b, key []byte, p *pipeline) {
	if len(b) < 20 {
		return
	}
	id, seq, flags := le.Uint16(b[1:]), le.Uint16(b[13:]), b[15]
	if flags&16 != 0 {
		*a = assembler{synced: true, next: seq, key: true}
	}
	if !a.synced || a.next != seq || a.started && id != a.id {
		a.reset(p)
		return
	}
	a.next++
	a.started = true
	a.id = id
	payload := b[20:]
	if flags&32 != 0 {
		c, e := aes.NewCipher(key)
		if e != nil {
			a.reset(p)
			return
		}
		payload = decrypt(c, make([]byte, 16), payload)
		if payload == nil {
			a.reset(p)
			return
		}
	}
	if len(a.data)+len(payload)*3/2+8 > maxFrame {
		a.reset(p)
		return
	}
	if flags&2 != 0 {
		if flags&1 != 0 {
			a.data = append(a.data, 0, 0, 0, 1)
		}
		zeros := 0
		for _, x := range payload {
			if zeros == 2 && x <= 3 {
				a.data = append(a.data, 3)
				zeros = 0
			}
			a.data = append(a.data, x)
			if x == 0 {
				zeros++
			} else {
				zeros = 0
			}
		}
	} else {
		a.data = append(a.data, payload...)
	}
	if flags&8 != 0 {
		if len(a.data) == 0 || !p.queue(unit{time.Now(), a.data, a.key}) {
			a.reset(p)
			return
		}
		a.data = nil
		a.started = false
		a.key = false
	}
}

type codecs interface {
	decodeVideo([]byte) (*frame, error)
	decodeAudio([]byte) []int16
	close()
}
type soundSink interface{ play([]int16) }

func (p *pipeline) workers(ctx context.Context, c codecs, s soundSink) func() {
	var wg sync.WaitGroup
	wg.Go(func() {
		waiting := true
		for {
			select {
			case <-ctx.Done():
				return
			case u := <-p.video:
				if time.Since(u.created) > 160*time.Millisecond {
					waiting = true
					p.skipped.Add(1)
					p.needKey.Store(true)
					continue
				}
				if waiting && !u.key {
					p.needKey.Store(true)
					continue
				}
				waiting = false
				pic, e := c.decodeVideo(u.data)
				if e != nil {
					waiting = true
					p.needKey.Store(true)
					p.skipped.Add(1)
					continue
				}
				if pic == nil {
					continue
				}
				p.decoded.Add(1)
				p.lastPicture.Store(time.Now().UnixMilli())
				if p.picture.Swap(pic) != nil {
					p.skipped.Add(1)
				}
			}
		}
	})
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-p.audio:
				if pcm := c.decodeAudio(b); len(pcm) > 0 {
					s.play(pcm)
				}
			}
		}
	})
	wg.Go(func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				if p.connected.Load() && !p.locked.Load() && now.UnixMilli()-p.lastPicture.Load() > 15000 {
					select {
					case p.failure <- errors.New("No picture. Try a lower video profile."):
					default:
					}
					return
				}
			}
		}
	})
	return wg.Wait
}
