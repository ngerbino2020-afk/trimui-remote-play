package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type fakeMedia struct{ audio atomic.Int32 }

func (*fakeMedia) decodeVideo([]byte) (*frame, error) { return testPattern(), nil }
func (*fakeMedia) decodeAudio([]byte) []int16         { return stereoTest() }
func (f *fakeMedia) play(p []int16)                   { f.audio.Store(int32(len(p))) }
func (*fakeMedia) close()                             {}
func TestWorkerShutdown(t *testing.T) {
	p := newPipeline()
	p.videoState(true, time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := new(fakeMedia)
	join := p.workers(ctx, f, f)
	p.queue(unit{time.Now().Add(-time.Second), []byte{1}, true, 1})
	p.queue(unit{time.Now(), []byte{2}, true, 1})
	p.enqueueAudio([]byte{3})
	deadline := time.Now().Add(time.Second)
	for (p.picture.Load() == nil || f.audio.Load() == 0) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	join()
	pic := p.picture.Load()
	if pic == nil || len(pic.planes[0]) != 640*360 || len(pic.planes[1]) != 320*180 || f.audio.Load() != 96000 || p.skipped.Load() != 1 || !p.needKey.Load() {
		t.Fatal("media handoff")
	}
}
func TestTriggers(t *testing.T) {
	cfg := defaults()
	cfg.DigitalTriggers = true
	p := cfg.apply(pad{buttons: 1 << 7})
	if p.axes[4] != 32767 || p.buttons != 0 {
		t.Fatal("digital trigger")
	}
}
func TestStreamFailure(t *testing.T) {
	l := link{phase: 2}
	l.control(append([]byte{2}, message{}.n(1, 1)...))
	if l.err == nil {
		t.Fatal("accepted denial")
	}
	l = link{}
	l.negotiate(parse(message{}.n(2, 3)))
	if l.err == nil {
		t.Fatal("accepted unsupported video")
	}
}
