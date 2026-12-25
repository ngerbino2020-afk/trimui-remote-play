package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"
)

// Keep the stage and errno, never a user path or loader output.
type launchFailure struct {
	stage string
	cause error
}

func (e *launchFailure) Error() string {
	var n syscall.Errno
	if !errors.As(e.cause, &n) {
		return "Decoder " + e.stage + " failed"
	}
	switch n {
	case syscall.ENOMEM:
		return "Decoder low memory. Restart handheld."
	case syscall.EAGAIN:
		return "Decoder busy. Restart handheld."
	}
	return fmt.Sprintf("Decoder %s failed (errno %d)", e.stage, int(n))
}
func (e *launchFailure) Unwrap() error { return e.cause }

// Retry a temporary resource shortage just once. A card path error gets
// one independent attempt with the same restricted worker credentials.
func openDecoder(start func(bool) (codecs, error)) (codecs, error) {
	c, err := start(false)
	var failure *launchFailure
	if !errors.As(err, &failure) {
		return c, err
	}
	if errors.Is(err, syscall.ENOMEM) || errors.Is(err, syscall.EAGAIN) {
		time.Sleep(250 * time.Millisecond)
		return start(false)
	}
	if failure.stage == "card launch" || failure.stage == "card libraries" {
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ETXTBSY) {
			return start(true)
		}
	}
	return c, err
}

// The source is an already-open regular file. Reject short or growing inputs.
func copyImage(dst io.Writer, src io.Reader, size, limit int64, digest string) error {
	if size <= 0 || size > limit {
		return malformed
	}
	hash := sha256.New()
	if digest != "" {
		dst = io.MultiWriter(dst, hash)
	}
	n, err := io.Copy(dst, io.LimitReader(src, size+1))
	if err != nil {
		return err
	}
	if n != size || (digest != "" && fmt.Sprintf("%x", hash.Sum(nil)) != digest) {
		return malformed
	}
	return nil
}
