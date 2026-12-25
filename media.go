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
	generation uint64
	created    time.Time
	w, h       int
	planes     [3][]byte
}
type unit struct {
	created    time.Time
	data       []byte
	key        bool
	generation uint64
}
type audioUnit struct {
	data       []byte
	generation uint64
}
type pipeline struct {
	audio                      chan audioUnit
	video                      chan unit
	failure                    chan error
	needKey, connected, locked atomic.Bool
	guard                      safety
	decoded, skipped           atomic.Uint64
	picture                    atomic.Pointer[frame]
	rumble                     atomic.Pointer[buzz]
}

func newPipeline() *pipeline {
	return &pipeline{audio: make(chan audioUnit, 6), video: make(chan unit, 4), failure: make(chan error, 1)}
}
func (p *pipeline) enqueueAudio(b []byte) {
	gen, ok := p.current()
	if !ok || len(b) == 0 || len(b) > 4096 {
		return
	}
	select {
	case p.audio <- audioUnit{append([]byte{}, b...), gen}:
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
	generation           uint64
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
	generation, ok := p.current()
	if !ok {
		return
	}
	if a.generation != generation {
		*a = assembler{}
	}
	if flags&16 != 0 {
		*a = assembler{generation: generation, synced: true, next: seq, key: true}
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
		if len(a.data) == 0 || !p.queue(unit{time.Now(), a.data, a.key, generation}) {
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
		var prev uint64
		for {
			select {
			case <-ctx.Done():
				return
			case u := <-p.video:
				gen, ok := p.current()
				if !ok || gen != u.generation {
					continue
				}
				if prev != gen {
					waiting = true
					prev = gen
				}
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
				if e == workerFailure {
					select {
					case p.failure <- e:
					default:
					}
					return
				}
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
				pic.generation = u.generation
				pic.created = u.created
				if gen, ok := p.current(); !ok || gen != u.generation {
					continue
				}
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
				if gen, ok := p.current(); !ok || gen != b.generation {
					continue
				}
				pcm := c.decodeAudio(b.data)
				if gen, ok := p.current(); ok && gen == b.generation && len(pcm) > 0 {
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
				if p.timedOut(now) {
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
