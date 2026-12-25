package main

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
)

func TestDecoderLaunchPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			stage string
			err   error
			modes []bool
		}{
			{"card launch", syscall.EACCES, []bool{false, true}},
			{"card launch", syscall.ENOENT, []bool{false, true}},
			{"card launch", syscall.ETXTBSY, []bool{false, true}},
			{"card libraries", syscall.EACCES, []bool{false, true}},
			{"card launch", syscall.ENOMEM, []bool{false, false}},
			{"card launch", syscall.EAGAIN, []bool{false, false}},
			{"card launch", syscall.EPERM, []bool{false}},
			{"pipe", syscall.EACCES, []bool{false}},
			{"card launch", malformed, []bool{false}},
		} {
			var calls []bool
			_, err := openDecoder(func(memory bool) (codecs, error) {
				calls = append(calls, memory)
				return nil, &launchFailure{tc.stage, &os.PathError{Op: "exec", Path: "private-path", Err: tc.err}}
			})
			if !slices.Equal(calls, tc.modes) || !errors.Is(err, tc.err) || strings.Contains(err.Error(), "private-path") {
				t.Fatalf("%s %v: calls %v result %v", tc.stage, tc.err, calls, err)
			}
		}
	})
}

func TestDecoderRetrySuccess(t *testing.T) {
	attempts := 0
	_, err := openDecoder(func(memory bool) (codecs, error) {
		attempts++
		if !memory {
			return nil, &launchFailure{"card launch", syscall.EACCES}
		}
		return nil, nil
	})
	if attempts != 2 || err != nil {
		t.Fatal("fallback", attempts, err)
	}
	for _, terminal := range []error{nil, workerFailure, errors.New("Cannot restrict decoder privileges")} {
		attempts = 0
		_, err = openDecoder(func(memory bool) (codecs, error) { attempts++; return nil, terminal })
		if attempts != 1 || err != terminal {
			t.Fatal("unexpected retry", terminal)
		}
	}
}

func TestDecoderImageBounds(t *testing.T) {
	const digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	for _, tc := range []struct {
		data string
		size int64
		hash string
		ok   bool
	}{
		{"abc", 3, digest, true}, {"abc", 3, "", true}, {"abc", 4, digest, false}, {"abc", 2, digest, false},
		{"abx", 3, digest, false}, {"", 0, "", false}, {"abcde", 5, "", false},
	} {
		var dst bytes.Buffer
		err := copyImage(&dst, strings.NewReader(tc.data), tc.size, 4, tc.hash)
		if (err == nil) != tc.ok || (tc.ok && dst.String() != tc.data) {
			t.Fatal(tc, err)
		}
	}
}
