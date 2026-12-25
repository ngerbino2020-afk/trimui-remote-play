package main

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// When the worker cannot traverse the card, hand it immutable, anonymous
// copies. Never copy process memory, session data or arbitrary card files.
// Child descriptors 3, 4 and 5 are the executable, OpenH264 and Opus.
func decoderImages(exe string) ([]*os.File, error) {
	dir := filepath.Join(filepath.Dir(exe), "..", "lib")
	var files []*os.File
	for _, image := range []struct {
		path          string
		limit         int64
		mode          os.FileMode
		stage, digest string
	}{
		{"/proc/self/exe", 16 << 20, 0555, "RAM program", ""},
		{filepath.Join(dir, "libopenh264.so"), 8 << 20, 0444, "RAM video", h264hash},
		{filepath.Join(dir, "libopus.so"), 8 << 20, 0444, "RAM audio", opusHash},
	} {
		f, err := sealedImage(image.path, image.limit, image.mode, image.digest)
		if err != nil {
			for _, prev := range files {
				prev.Close()
			}
			return nil, &launchFailure{image.stage, err}
		}
		files = append(files, f)
	}
	return files, nil
}

func sealedImage(path string, limit int64, mode os.FileMode, digest string) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_NONBLOCK
	if path != "/proc/self/exe" {
		flags |= unix.O_NOFOLLOW
	}
	src, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, malformed
	}
	fd, err := unix.MemfdCreate("remoteplay-codec", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, err
	}
	dst := os.NewFile(uintptr(fd), "remoteplay-codec")
	defer dst.Close()
	if err = copyImage(dst, src, st.Size(), limit, digest); err != nil {
		return nil, err
	}
	if err = dst.Chmod(mode); err != nil {
		return nil, err
	}
	const seals = unix.F_SEAL_WRITE | unix.F_SEAL_GROW | unix.F_SEAL_SHRINK | unix.F_SEAL_SEAL
	if _, err = unix.FcntlInt(dst.Fd(), unix.F_ADD_SEALS, seals); err != nil {
		return nil, err
	}
	// Reopen read-only, at offset zero. The writer closes before exec.
	return os.Open(fmt.Sprintf("/proc/self/fd/%d", fd))
}
