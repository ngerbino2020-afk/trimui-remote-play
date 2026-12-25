package main

import (
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Re-exec with a clean environment and lower privileges before any media is
// passed to native code. Stock TG5040 1.1.1 has no seccomp or namespace support.
func newNative() (codecs, error) {
	return openDecoder(startDecoder)
}

func startDecoder(memory bool) (codecs, error) {
	path, e := os.Executable()
	if e != nil {
		return nil, &launchFailure{"program path", e}
	}
	stage := "card launch"
	cmd := exec.Command(path, "--codec-worker")
	if memory {
		files, err := decoderImages(path)
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			defer file.Close()
		}
		stage = "RAM launch"
		cmd = exec.Command("/proc/self/fd/3", "--codec-worker-ram")
		cmd.ExtraFiles = files
	}
	cmd.Dir = "/"
	cmd.Env = []string{"LD_LIBRARY_PATH=/lib:/usr/lib", "GOTRACEBACK=none", "GOMAXPROCS=2", "GOMEMLIMIT=64MiB"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: 65534, Gid: 65534}
	}
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, &launchFailure{"pipe", e}
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		in.Close()
		return nil, &launchFailure{"pipe", e}
	}
	if e = cmd.Start(); e != nil {
		in.Close()
		out.Close()
		return nil, &launchFailure{stage, e}
	}
	b := &bridge{input: in, output: out, kill: func() {
		cmd.Process.Kill()
		in.Close()
		out.Close()
	}, wait: func() { cmd.Wait() }}
	timer := time.AfterFunc(5*time.Second, b.kill)
	var ready [1]byte
	_, e = io.ReadFull(out, ready[:])
	timer.Stop()
	if e != nil || ready[0] != 1 {
		b.close()
		if ready[0] == 3 && memory {
			return nil, &launchFailure{"RAM libraries", syscall.EACCES}
		}
		if ready[0] == 3 && !memory {
			return nil, &launchFailure{"card libraries", syscall.EACCES}
		}
		if ready[0] == 4 {
			return nil, errors.New("Decoder library check failed. Verify package.")
		}
		if ready[0] == 2 {
			return nil, errors.New("Cannot restrict decoder privileges")
		}
		return nil, errors.New("Decoder did not respond. Restart handheld.")
	}
	return b, nil
}
func codecWorker(memory bool) {
	if os.Getuid() == 0 || os.Geteuid() == 0 || os.Getegid() == 0 ||
		unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil ||
		unix.Setrlimit(unix.RLIMIT_CORE, &unix.Rlimit{}) != nil {
		os.Stdout.Write([]byte{2})
		return
	}
	c, err := loadCodecs(memory)
	if err != nil {
		status := byte(4)
		if errors.Is(err, syscall.EACCES) {
			status = 3
		}
		os.Stdout.Write([]byte{status})
		return
	}
	defer c.close()
	if unix.Setrlimit(unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: 32, Max: 32}) != nil {
		return
	}
	if _, err = os.Stdout.Write([]byte{1}); err == nil {
		serveCodec(os.Stdin, os.Stdout, c)
	}
}
