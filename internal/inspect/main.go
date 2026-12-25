// Inspect the architecture and runtime requirements without loading any code.
package main

import (
	"compress/bzip2"
	"crypto/sha256"
	"debug/elf"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	for _, p := range os.Args[1:] {
		if strings.HasSuffix(p, ".bz2") {
			f, e := os.Open(p)
			if e != nil {
				panic(e)
			}
			b, e := io.ReadAll(io.LimitReader(bzip2.NewReader(f), 8<<20))
			f.Close()
			if e != nil {
				panic(e)
			}
			fmt.Printf("%x\n", sha256.Sum256(b))
			p = strings.TrimSuffix(p, ".bz2")
			if e = os.WriteFile(p, b, 0644); e != nil {
				panic(e)
			}
		}
		f, e := elf.Open(p)
		if e != nil {
			panic(e)
		}
		l, _ := f.ImportedLibraries()
		fmt.Println(p, f.Machine, l)
		syms, _ := f.ImportedSymbols()
		seen := map[string]bool{}
		for _, s := range syms {
			if !seen[s.Version] {
				fmt.Print(s.Version, " ")
				seen[s.Version] = true
			}
		}
		fmt.Println()
		f.Close()
	}
}
