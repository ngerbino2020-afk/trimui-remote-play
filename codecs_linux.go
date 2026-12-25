package main

import (
	"errors"
	"fmt"
	"github.com/ebitengine/purego"
	"io"
	"os"
	"path/filepath"
	"unsafe"
)

// AArch64 C ABI from Cisco's ISVCDecoderVtbl and SBufferInfo.
type decoderOptions struct {
	file         uintptr
	load         uint32
	layer        uint8
	_            [3]byte
	conceal      int32
	parse        uint8
	_            [3]byte
	size, format uint32
}
type bufferInfo struct {
	ready                 int32
	_                     uint32
	in, out               uint64
	width, height, format int32
	strides               [2]int32
	_                     uint32
	planes                [3]unsafe.Pointer
}
type native struct {
	video, audio unsafe.Pointer
	vh, ah       uintptr
	files        []*os.File
	uninit       func(unsafe.Pointer) int64
	destroy      func(unsafe.Pointer)
	decode       func(unsafe.Pointer, *byte, int32, *[3]unsafe.Pointer, *bufferInfo) int32
	opus         func(unsafe.Pointer, *byte, int32, *int16, int32, int32) int32
	free         func(unsafe.Pointer)
	pcm          [5760 * 2]int16
}

const h264hash = "9ac664b0154fd0868491c2a904397b8a05779874c0603b8b1f16ad15de1ffd82"
const opusHash = "70eda5b43974a0adfc9eea77f2a1c3dc0a49f68dd181b8cb1816e73bb2d38ccb"

func (n *native) verified(path, digest string) (uintptr, error) {
	f, e := os.Open(path)
	if e != nil {
		return 0, e
	}
	n.files = append(n.files, f)
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 8<<20 {
		return 0, malformed
	}
	if e = copyImage(io.Discard, f, info.Size(), 8<<20, digest); e != nil {
		return 0, malformed
	}
	// Load the same file descriptor that was checked.
	return purego.Dlopen(fmt.Sprintf("/proc/self/fd/%d", f.Fd()), purego.RTLD_NOW|purego.RTLD_LOCAL)
}
func loadCodecs(memory bool) (codecs, error) {
	video, audio := "/proc/self/fd/4", "/proc/self/fd/5"
	if !memory {
		exe, e := os.Executable()
		if e != nil {
			return nil, e
		}
		dir := filepath.Join(filepath.Dir(exe), "..", "lib")
		video, audio = filepath.Join(dir, "libopenh264.so"), filepath.Join(dir, "libopus.so")
	}
	n := new(native)
	success := false
	defer func() {
		if !success {
			n.close()
		}
	}()
	var e error
	// Keep the descriptors distinct for dynamic loader path caching.
	n.vh, e = n.verified(video, h264hash)
	if e != nil {
		return nil, fmt.Errorf("OpenH264 unavailable: %w", e)
	}
	var create func(*unsafe.Pointer) int32
	purego.RegisterLibFunc(&create, n.vh, "WelsCreateDecoder")
	purego.RegisterLibFunc(&n.destroy, n.vh, "WelsDestroyDecoder")
	if create(&n.video) != 0 || n.video == nil {
		return nil, errors.New("Video decoder unavailable")
	}
	methods := *(**[4]uintptr)(n.video)
	var init func(unsafe.Pointer, *decoderOptions) int64
	purego.RegisterFunc(&init, methods[0])
	purego.RegisterFunc(&n.uninit, methods[1])
	purego.RegisterFunc(&n.decode, methods[3])
	if init(n.video, &decoderOptions{layer: 255, size: 8}) != 0 {
		return nil, errors.New("Cannot initialize H.264")
	}
	n.ah, e = n.verified(audio, opusHash)
	if e != nil {
		return nil, fmt.Errorf("Opus unavailable: %w", e)
	}
	var makeAudio func(int32, int32, *int32) unsafe.Pointer
	purego.RegisterLibFunc(&makeAudio, n.ah, "opus_decoder_create")
	purego.RegisterLibFunc(&n.free, n.ah, "opus_decoder_destroy")
	purego.RegisterLibFunc(&n.opus, n.ah, "opus_decode")
	var status int32
	n.audio = makeAudio(48000, 2, &status)
	if status != 0 || n.audio == nil {
		return nil, errors.New("Cannot initialize Opus")
	}
	success = true
	return n, nil
}
func (n *native) close() {
	if n.audio != nil {
		n.free(n.audio)
	}
	if n.video != nil {
		n.uninit(n.video)
		n.destroy(n.video)
	}
	if n.ah != 0 {
		purego.Dlclose(n.ah)
	}
	if n.vh != 0 {
		purego.Dlclose(n.vh)
	}
	for _, f := range n.files {
		f.Close()
	}
}
func (n *native) decodeAudio(b []byte) []int16 {
	if len(b) == 0 {
		return nil
	}
	size := n.opus(n.audio, &b[0], int32(len(b)), &n.pcm[0], 5760, 0)
	if size <= 0 || size > 5760 {
		return nil
	}
	return n.pcm[:size*2]
}
func (n *native) decodeVideo(b []byte) (*frame, error) {
	if len(b) == 0 {
		return nil, malformed
	}
	var dest [3]unsafe.Pointer
	var info bufferInfo
	status := n.decode(n.video, &b[0], int32(len(b)), &dest, &info)
	if info.ready != 1 {
		if status&^1 != 0 {
			return nil, malformed
		}
		return nil, nil
	}
	w, h := int(info.width), int(info.height)
	if w < 2 || h < 2 || w > 1920 || h > 1088 || w%2 != 0 || h%2 != 0 || info.format != 23 {
		return nil, malformed
	}
	out := &frame{w: w, h: h}
	for i, addr := range dest {
		if i == 1 {
			w /= 2
			h /= 2
		}
		pitch := int(info.strides[min(i, 1)])
		if pitch < w || pitch > 8192 || addr == nil {
			return nil, malformed
		}
		plane := make([]byte, w*h)
		for y := 0; y < h; y++ {
			copy(plane[y*w:], unsafe.Slice((*byte)(unsafe.Add(addr, y*pitch)), w))
		}
		out.planes[i] = plane
	}
	return out, nil
}
