// Command check-pe-imports inspects a Windows PE32/PE32+ binary or DLL by
// directly parsing its PE Import Directory Table and fails if it has zero
// parsed imports or dynamically depends on non-OS runtime DLLs (MSVC
// redistributable or MinGW runtime DLLs) that are absent on clean Windows.
//
// Note: Go's stdlib (*pe.File).ImportedLibraries() is an unimplemented stub
// that always returns (nil, nil), so this tool parses IMAGE_IMPORT_DESCRIPTOR
// entries directly from DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT].
package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const importDescriptorSize = 20

var forbiddenPrefixes = []string{
	"vcruntime",
	"msvcp",
	"concrt",
	"libwinpthread",
	"libgcc_s",
	"libstdc++",
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintf(stderr, "usage: go run ./scripts/check-pe-imports.go <path-to-dll>\n")
		return 2
	}
	if _, err := checkPEImports(args[0], stdout); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}
	return 0
}

func checkPEImports(path string, stdout io.Writer) ([]string, error) {
	f, err := pe.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open PE %s: %w", path, err)
	}
	defer f.Close()

	libs, err := parseImportedLibraries(f)
	if err != nil {
		return nil, fmt.Errorf("read PE imports %s: %w", path, err)
	}

	fmt.Fprintf(stdout, "PE imports of %s:\n", path)
	for _, lib := range libs {
		fmt.Fprintf(stdout, "  - %s\n", lib)
	}

	if bad := findForbiddenImports(libs); len(bad) > 0 {
		return libs, fmt.Errorf("%s depends on non-OS runtime DLLs: %s", path, strings.Join(bad, ", "))
	}
	return libs, nil
}

func findForbiddenImports(libs []string) []string {
	var bad []string
	for _, lib := range libs {
		low := strings.ToLower(strings.TrimSpace(lib))
		for _, pref := range forbiddenPrefixes {
			if strings.HasPrefix(low, pref) {
				bad = append(bad, lib)
				break
			}
		}
	}
	return bad
}

func parseImportedLibraries(f *pe.File) ([]string, error) {
	if f.OptionalHeader == nil {
		return nil, errors.New("PE file has no optional header")
	}

	var numDD uint32
	var importDir pe.DataDirectory
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		numDD = oh.NumberOfRvaAndSizes
		if numDD > pe.IMAGE_DIRECTORY_ENTRY_IMPORT {
			importDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
		}
	case *pe.OptionalHeader32:
		numDD = oh.NumberOfRvaAndSizes
		if numDD > pe.IMAGE_DIRECTORY_ENTRY_IMPORT {
			importDir = oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
		}
	default:
		return nil, fmt.Errorf("unsupported PE optional header type %T", f.OptionalHeader)
	}

	if numDD <= pe.IMAGE_DIRECTORY_ENTRY_IMPORT || importDir.VirtualAddress == 0 {
		return nil, errors.New("PE file has no import directory table")
	}

	sectionCache := make(map[*pe.Section][]byte, len(f.Sections))
	table, err := rvaToBytes(f, sectionCache, importDir.VirtualAddress)
	if err != nil {
		return nil, fmt.Errorf("locate import directory table at RVA 0x%x: %w", importDir.VirtualAddress, err)
	}

	if importDir.Size > 0 {
		if importDir.Size < importDescriptorSize {
			return nil, fmt.Errorf("import directory size %d is smaller than one %d-byte descriptor", importDir.Size, importDescriptorSize)
		}
		if uint32(len(table)) > importDir.Size {
			table = table[:importDir.Size]
		}
	}

	var libs []string
	for off := 0; off+importDescriptorSize <= len(table); off += importDescriptorSize {
		origFirstThunk := binary.LittleEndian.Uint32(table[off : off+4])
		timeDateStamp := binary.LittleEndian.Uint32(table[off+4 : off+8])
		forwarderChain := binary.LittleEndian.Uint32(table[off+8 : off+12])
		nameRVA := binary.LittleEndian.Uint32(table[off+12 : off+16])
		firstThunk := binary.LittleEndian.Uint32(table[off+16 : off+20])

		// All-zero 20-byte sentinel terminates the Import Directory Table.
		if origFirstThunk == 0 && timeDateStamp == 0 && forwarderChain == 0 && nameRVA == 0 && firstThunk == 0 {
			break
		}
		if nameRVA == 0 {
			return nil, fmt.Errorf("import descriptor %d has zero Name RVA", off/importDescriptorSize)
		}

		name, err := readNullTerminatedASCII(f, sectionCache, nameRVA)
		if err != nil {
			return nil, fmt.Errorf("read import descriptor %d DLL name: %w", off/importDescriptorSize, err)
		}
		libs = append(libs, name)
	}

	if len(libs) == 0 {
		return nil, errors.New("PE import directory parsed zero imported libraries")
	}
	return libs, nil
}

func rvaToBytes(f *pe.File, cache map[*pe.Section][]byte, rva uint32) ([]byte, error) {
	for _, s := range f.Sections {
		span := s.VirtualSize
		if s.Size > span {
			span = s.Size
		}
		if span == 0 {
			continue
		}
		if s.VirtualAddress <= rva && rva-s.VirtualAddress < span {
			if s.Offset == 0 || s.Size == 0 {
				return nil, fmt.Errorf("RVA 0x%x maps to section %q with no raw file data", rva, s.Name)
			}
			data, ok := cache[s]
			if !ok {
				var err error
				data, err = s.Data()
				if err != nil {
					return nil, fmt.Errorf("read section %q data: %w", s.Name, err)
				}
				cache[s] = data
			}
			off := rva - s.VirtualAddress
			if off >= uint32(len(data)) {
				return nil, fmt.Errorf("RVA 0x%x (offset 0x%x) exceeds section %q raw length 0x%x", rva, off, s.Name, len(data))
			}
			return data[off:], nil
		}
	}
	return nil, fmt.Errorf("RVA 0x%x does not map to any PE section", rva)
}

func readNullTerminatedASCII(f *pe.File, cache map[*pe.Section][]byte, rva uint32) (string, error) {
	buf, err := rvaToBytes(f, cache, rva)
	if err != nil {
		return "", err
	}
	end := bytes.IndexByte(buf, 0)
	if end < 0 {
		return "", fmt.Errorf("unterminated DLL name at RVA 0x%x", rva)
	}
	if end == 0 {
		return "", fmt.Errorf("empty DLL name at RVA 0x%x", rva)
	}
	return string(buf[:end]), nil
}
