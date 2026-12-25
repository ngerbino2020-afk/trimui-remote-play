// Package a fixed list of regular files. SetMode stamps the Unix creator
// field even when this program is built and run on Windows.
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, path string) {
	if !ok {
		panic("invalid package: " + path)
	}
}

func main() {
	dir, dst := os.Args[1], os.Args[2]
	paths := append(os.Args[3:], "SHA256SUMS.txt")
	file, err := os.Create(dst + ".tmp")
	check(err)
	z := zip.NewWriter(file)
	hashes := make(map[string][32]byte)
	modes := make(map[string]os.FileMode)
	for _, p := range paths {
		key := "Apps/RemotePlay/" + p
		_, dup := modes[key]
		require(filepath.IsLocal(p) && !strings.ContainsAny(p, "\\:") && !strings.Contains(p, "..") && !dup, p)
		input := filepath.Join(dir, p)
		st, e := os.Lstat(input)
		check(e)
		require(st.Mode().IsRegular(), p)
		data, e := os.ReadFile(input)
		check(e)
		mode := os.FileMode(0644)
		if p == "launch.sh" || p == "bin/remoteplay" {
			mode = 0755
		}
		if p == "launch.sh" {
			exe, e := os.ReadFile(filepath.Join(dir, "bin", "remoteplay"))
			check(e)
			require(bytes.Contains(data, []byte(fmt.Sprintf("'%x'", sha256.Sum256(exe)))), "launch digest")
			require(bytes.HasPrefix(data, []byte("#!/bin/sh\n")) && !bytes.ContainsRune(data, '\r'), p)
		}
		if p == "bin/remoteplay" || strings.HasSuffix(p, ".so") {
			f, e := elf.NewFile(bytes.NewReader(data))
			check(e)
			require(f.Type == elf.ET_DYN && f.Machine == elf.EM_AARCH64, p)
			var nx, relro bool
			for _, h := range f.Progs {
				switch h.Type {
				case elf.PT_GNU_STACK:
					nx = h.Flags&elf.PF_X == 0
				case elf.PT_GNU_RELRO:
					relro = true
				}
			}
			require(nx && relro, p+" stack/RELRO")
			f.Close()
		}
		h := zip.FileHeader{Name: key, Method: zip.Deflate, Modified: time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)}
		h.SetMode(mode)
		out, e := z.CreateHeader(&h)
		check(e)
		_, e = out.Write(data)
		check(e)
		hashes[key] = sha256.Sum256(data)
		modes[key] = mode
	}
	check(z.Close())
	check(file.Close())
	r, e := zip.OpenReader(dst + ".tmp")
	check(e)
	for _, member := range r.File {
		key := member.Name
		require(modes[key] != 0 && member.Mode() == modes[key], key)
		stream, e := member.Open()
		check(e)
		data, e := io.ReadAll(stream)
		check(e)
		check(stream.Close())
		require(sha256.Sum256(data) == hashes[key], key)
		delete(modes, key)
	}
	check(r.Close())
	require(len(modes) == 0, "missing files")
	check(os.Rename(dst+".tmp", dst))
	fmt.Printf("Verified %d archive entries, Unix modes and ARM64 hardening\n", len(paths))
}
