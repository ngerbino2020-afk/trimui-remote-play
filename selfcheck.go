package main

import _ "embed"

// Two locally generated, baseline IDR frames with independently decoded
// reference values, including distinct chroma to detect swapped U/V planes.
//
//go:embed testdata/red.h264
var redIDR []byte

//go:embed testdata/blue.h264
var blueIDR []byte

func codecCheck(c codecs, show func(*frame) bool) string {
	pcm := c.decodeAudio([]byte{0xf8, 0xff, 0xfe})
	if len(pcm) != 1920 {
		return "Opus check failed"
	}
	for _, item := range []struct {
		packet []byte
		values [3]int
	}{
		{redIDR, [3]int{81, 90, 240}}, {blueIDR, [3]int{41, 240, 110}},
	} {
		f, err := c.decodeVideo(item.packet)
		if err != nil || f == nil || f.w != 160 || f.h != 96 {
			return "H.264 frame check failed"
		}
		for i, plane := range f.planes {
			n := 160 * 96
			if i != 0 {
				n /= 4
			}
			if len(plane) != n {
				return "Unexpected picture size"
			}
			for _, b := range plane {
				if d := int(b) - item.values[i]; d < -3 || d > 3 {
					return "H.264 color check failed"
				}
			}
		}
		if !show(f) {
			return "Cannot present decoded video"
		}
	}
	return "H.264 red and blue frames and Opus passed."
}
