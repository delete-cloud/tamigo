//go:build ignore

// Command check-pe-imports inspects a Windows PE binary/DLL using Go's stdlib
// debug/pe package and fails if it dynamically depends on non-OS runtime DLLs
// (MSVC redistributable or MinGW runtime DLLs) that are absent on clean Windows.
package main

import (
	"debug/pe"
	"fmt"
	"os"
	"strings"
)

var forbiddenPrefixes = []string{
	"vcruntime",
	"msvcp",
	"concrt",
	"libwinpthread",
	"libgcc_s",
	"libstdc++",
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: go run ./scripts/check-pe-imports.go <path-to-dll>\n")
		os.Exit(2)
	}
	path := os.Args[1]
	f, err := pe.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open PE %s: %v\n", path, err)
		os.Exit(1)
	}
	defer f.Close()

	libs, err := f.ImportedLibraries()
	if err != nil {
		fmt.Fprintf(os.Stderr, "read PE imports %s: %v\n", path, err)
		os.Exit(1)
	}
	var bad []string
	fmt.Printf("PE imports of %s:\n", path)
	for _, lib := range libs {
		fmt.Printf("  - %s\n", lib)
		low := strings.ToLower(strings.TrimSpace(lib))
		for _, pref := range forbiddenPrefixes {
			if strings.HasPrefix(low, pref) {
				bad = append(bad, lib)
				break
			}
		}
	}
	if len(bad) > 0 {
		fmt.Fprintf(os.Stderr, "ERROR: %s depends on non-OS runtime DLLs: %s\n", path, strings.Join(bad, ", "))
		os.Exit(1)
	}
}
