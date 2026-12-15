package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type syntheticSection struct {
	name                string
	virtualAddr         uint32
	virtualSize         uint32
	keepZeroVirtualSize bool
	data                []byte
}

// buildSyntheticPE constructs a minimal valid PE32 or PE32+ DLL image containing
// the specified sections and optional Import DataDirectory entry.
func buildSyntheticPE(t *testing.T, pe64 bool, importDir pe.DataDirectory, sections []syntheticSection) string {
	t.Helper()

	var buf bytes.Buffer

	// 128-byte DOS stub with MZ magic and PE signature offset at 0x3c.
	dos := make([]byte, 0x80)
	dos[0] = 'M'
	dos[1] = 'Z'
	binary.LittleEndian.PutUint32(dos[0x3c:0x40], 0x80)
	buf.Write(dos)

	// PE signature.
	buf.Write([]byte{'P', 'E', 0, 0})

	var optHeaderSize uint16
	var machine uint16
	if pe64 {
		machine = pe.IMAGE_FILE_MACHINE_AMD64
		optHeaderSize = uint16(binary.Size(pe.OptionalHeader64{}))
	} else {
		machine = pe.IMAGE_FILE_MACHINE_I386
		optHeaderSize = uint16(binary.Size(pe.OptionalHeader32{}))
	}

	fh := pe.FileHeader{
		Machine:              machine,
		NumberOfSections:     uint16(len(sections)),
		SizeOfOptionalHeader: optHeaderSize,
		Characteristics:      0x2002, // IMAGE_FILE_DLL | IMAGE_FILE_EXECUTABLE_IMAGE
	}
	if err := binary.Write(&buf, binary.LittleEndian, fh); err != nil {
		t.Fatalf("write file header: %v", err)
	}

	if pe64 {
		var oh pe.OptionalHeader64
		oh.Magic = 0x20b
		oh.SectionAlignment = 0x1000
		oh.FileAlignment = 0x200
		oh.NumberOfRvaAndSizes = 16
		oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT] = importDir
		if err := binary.Write(&buf, binary.LittleEndian, oh); err != nil {
			t.Fatalf("write PE32+ optional header: %v", err)
		}
	} else {
		var oh pe.OptionalHeader32
		oh.Magic = 0x10b
		oh.SectionAlignment = 0x1000
		oh.FileAlignment = 0x200
		oh.NumberOfRvaAndSizes = 16
		oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT] = importDir
		if err := binary.Write(&buf, binary.LittleEndian, oh); err != nil {
			t.Fatalf("write PE32 optional header: %v", err)
		}
	}

	// Calculate raw data offsets aligned to 0x200 after all headers.
	headersEnd := buf.Len() + len(sections)*binary.Size(pe.SectionHeader32{})
	nextRawOff := alignUp(headersEnd, 0x200)

	rawOffsets := make([]uint32, len(sections))
	paddedDatas := make([][]byte, len(sections))
	for i, sec := range sections {
		rawOffsets[i] = uint32(nextRawOff)
		rawLen := alignUp(len(sec.data), 0x200)
		if rawLen == 0 {
			rawLen = 0x200
		}
		padded := make([]byte, rawLen)
		copy(padded, sec.data)
		paddedDatas[i] = padded
		nextRawOff += rawLen

		var sh pe.SectionHeader32
		copy(sh.Name[:], sec.name)
		sh.VirtualSize = sec.virtualSize
		if sh.VirtualSize == 0 && !sec.keepZeroVirtualSize {
			sh.VirtualSize = uint32(len(sec.data))
		}
		sh.VirtualAddress = sec.virtualAddr
		sh.SizeOfRawData = uint32(rawLen)
		sh.PointerToRawData = rawOffsets[i]
		sh.Characteristics = 0x40000040 // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ
		if err := binary.Write(&buf, binary.LittleEndian, sh); err != nil {
			t.Fatalf("write section header %q: %v", sec.name, err)
		}
	}

	for i, padded := range paddedDatas {
		for buf.Len() < int(rawOffsets[i]) {
			buf.WriteByte(0)
		}
		buf.Write(padded)
	}

	outPath := filepath.Join(t.TempDir(), "fixture.dll")
	if err := os.WriteFile(outPath, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write PE fixture: %v", err)
	}
	return outPath
}

func alignUp(n, align int) int {
	if n%align == 0 {
		return n
	}
	return n + (align - n%align)
}

// buildImportSection builds a single .idata section containing IMAGE_IMPORT_DESCRIPTORs
// followed by an all-zero sentinel and null-terminated ASCII DLL names.
func buildImportSection(baseRVA uint32, dlls []string) ([]byte, pe.DataDirectory) {
	descTableSize := uint32((len(dlls) + 1) * 20)
	var namesBuf bytes.Buffer
	nameRVAs := make([]uint32, len(dlls))
	for i, dll := range dlls {
		nameRVAs[i] = baseRVA + descTableSize + uint32(namesBuf.Len())
		namesBuf.WriteString(dll)
		namesBuf.WriteByte(0)
	}

	var sec bytes.Buffer
	for i := range dlls {
		var desc [20]byte
		// Populate OriginalFirstThunk=0 (valid in some linkers!), Name=nameRVAs[i], FirstThunk=baseRVA+0x100+4*i
		binary.LittleEndian.PutUint32(desc[12:16], nameRVAs[i])
		binary.LittleEndian.PutUint32(desc[16:20], baseRVA+descTableSize+uint32(namesBuf.Len())+uint32(i*8))
		sec.Write(desc[:])
	}
	// All-zero sentinel descriptor.
	sec.Write(make([]byte, 20))
	sec.Write(namesBuf.Bytes())

	return sec.Bytes(), pe.DataDirectory{
		VirtualAddress: baseRVA,
		Size:           descTableSize,
	}
}

func runCLI(t *testing.T, dllPath string) (stdout string, stderr string, err error) {
	t.Helper()
	cmd := exec.Command("go", "run", "./check-pe-imports.go", dllPath)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

func TestCheckPEImports_OSOnlyDLLsPass(t *testing.T) {
	dlls := []string{
		"KERNEL32.dll",
		"WS2_32.dll",
		"ucrtbase.dll",
		"api-ms-win-crt-runtime-l1-1-0.dll",
	}
	secData, impDir := buildImportSection(0x2000, dlls)
	path := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: secData},
	})

	stdout, stderr, err := runCLI(t, path)
	if err != nil {
		t.Fatalf("expected OS-only PE32+ DLL to pass, got err=%v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	for _, want := range dlls {
		if !strings.Contains(stdout, "- "+want) {
			t.Errorf("stdout missing imported DLL %q:\n%s", want, stdout)
		}
	}
}

func TestCheckPEImports_ForbiddenMinGWDLLFails(t *testing.T) {
	dlls := []string{
		"KERNEL32.dll",
		"libwinpthread-1.dll",
		"libgcc_s_seh-1.dll",
		"libstdc++-6.dll",
	}
	secData, impDir := buildImportSection(0x2000, dlls)
	path := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: secData},
	})

	stdout, stderr, err := runCLI(t, path)
	if err == nil {
		t.Fatalf("expected MinGW runtime DLL imports to fail non-zero, but passed!\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	for _, wantBad := range []string{"libwinpthread-1.dll", "libgcc_s_seh-1.dll", "libstdc++-6.dll"} {
		if !strings.Contains(stderr, wantBad) {
			t.Errorf("stderr missing forbidden DLL %q:\n%s", wantBad, stderr)
		}
	}
}

func TestCheckPEImports_ForbiddenMSVCDLLFailsCaseInsensitive(t *testing.T) {
	dlls := []string{
		"KERNEL32.dll",
		"VCRUNTIME140.dll",
		"MSVCP140.dll",
		"CONCRT140.dll",
	}
	secData, impDir := buildImportSection(0x2000, dlls)
	path := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: secData},
	})

	stdout, stderr, err := runCLI(t, path)
	if err == nil {
		t.Fatalf("expected MSVC runtime DLL imports to fail non-zero, but passed!\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	for _, wantBad := range []string{"VCRUNTIME140.dll", "MSVCP140.dll", "CONCRT140.dll"} {
		if !strings.Contains(stderr, wantBad) {
			t.Errorf("stderr missing forbidden DLL %q:\n%s", wantBad, stderr)
		}
	}
}

func TestCheckPEImports_PE32FormatSupported(t *testing.T) {
	dlls := []string{
		"KERNEL32.dll",
		"libgcc_s_dw2-1.dll",
	}
	secData, impDir := buildImportSection(0x2000, dlls)
	path := buildSyntheticPE(t, false, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: secData},
	})

	stdout, stderr, err := runCLI(t, path)
	if err == nil {
		t.Fatalf("expected PE32 forbidden import to fail non-zero, but passed!\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if !strings.Contains(stdout, "- KERNEL32.dll") {
		t.Errorf("stdout missing KERNEL32.dll:\n%s", stdout)
	}
	if !strings.Contains(stderr, "libgcc_s_dw2-1.dll") {
		t.Errorf("stderr missing libgcc_s_dw2-1.dll:\n%s", stderr)
	}
}

func TestCheckPEImports_NamesInSeparateSection(t *testing.T) {
	// Put IMAGE_IMPORT_DESCRIPTORs in .idata (RVA 0x2000) and DLL name strings in .rdata (RVA 0x3000).
	const idataRVA = 0x2000
	const rdataRVA = 0x3000

	var rdata bytes.Buffer
	k32RVA := uint32(rdataRVA + rdata.Len())
	rdata.WriteString("KERNEL32.dll\x00")
	wsRVA := uint32(rdataRVA + rdata.Len())
	rdata.WriteString("WS2_32.dll\x00")

	var idata bytes.Buffer
	var d1, d2 [20]byte
	binary.LittleEndian.PutUint32(d1[12:16], k32RVA)
	binary.LittleEndian.PutUint32(d1[16:20], idataRVA+0x100)
	binary.LittleEndian.PutUint32(d2[12:16], wsRVA)
	binary.LittleEndian.PutUint32(d2[16:20], idataRVA+0x108)
	idata.Write(d1[:])
	idata.Write(d2[:])
	idata.Write(make([]byte, 20)) // sentinel

	impDir := pe.DataDirectory{
		VirtualAddress: idataRVA,
		Size:           60,
	}
	path := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: idataRVA, data: idata.Bytes()},
		{name: ".rdata", virtualAddr: rdataRVA, data: rdata.Bytes()},
	})

	stdout, stderr, err := runCLI(t, path)
	if err != nil {
		t.Fatalf("expected cross-section import names to parse and pass, got err=%v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "- KERNEL32.dll") || !strings.Contains(stdout, "- WS2_32.dll") {
		t.Fatalf("expected both cross-section DLL names in stdout:\n%s", stdout)
	}
}

func TestCheckPEImports_ZeroImportsFailsFast(t *testing.T) {
	t.Run("missing import directory", func(t *testing.T) {
		path := buildSyntheticPE(t, true, pe.DataDirectory{}, []syntheticSection{
			{name: ".text", virtualAddr: 0x1000, data: []byte{0xc3}},
		})
		stdout, stderr, err := runCLI(t, path)
		if err == nil {
			t.Fatalf("expected PE with missing import directory to fail fast, but passed!\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
		}
	})

	t.Run("empty import directory sentinel only", func(t *testing.T) {
		secData, impDir := buildImportSection(0x2000, nil)
		path := buildSyntheticPE(t, true, impDir, []syntheticSection{
			{name: ".idata", virtualAddr: 0x2000, data: secData},
		})
		stdout, stderr, err := runCLI(t, path)
		if err == nil {
			t.Fatalf("expected PE with zero import descriptors to fail fast, but passed!\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
		}
	})
}

func TestCheckPEImports_GoStdlibRealPEFixtures(t *testing.T) {
	testdataDir := filepath.Join(runtime.GOROOT(), "src", "debug", "pe", "testdata")
	fixtures := []struct {
		name         string
		wantContains []string
	}{
		{
			name:         "gcc-amd64-mingw-exec",
			wantContains: []string{"KERNEL32.dll", "msvcrt.dll"},
		},
		{
			name:         "gcc-386-mingw-exec",
			wantContains: []string{"KERNEL32.dll", "msvcrt.dll"},
		},
	}

	foundAny := false
	for _, tc := range fixtures {
		p := filepath.Join(testdataDir, tc.name)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		foundAny = true
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, err := runCLI(t, p)
			if err != nil {
				t.Fatalf("expected real Go stdlib fixture %s to pass OS-only check, got err=%v\nstdout:\n%s\nstderr:\n%s", tc.name, err, stdout, stderr)
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(strings.ToLower(stdout), "- "+strings.ToLower(want)) {
					t.Errorf("stdout for %s missing expected real import %q:\n%s", tc.name, want, stdout)
				}
			}
		})
	}
	if !foundAny {
		t.Skipf("Go stdlib PE testdata not present under %s", testdataDir)
	}
}

func TestParseImportedLibraries_ZeroImportDirSizeAndZeroVirtualSize(t *testing.T) {
	dlls := []string{"KERNEL32.dll", "BCRYPT.dll"}
	secData, impDir := buildImportSection(0x2000, dlls)
	impDir.Size = 0 // rely on all-zero sentinel when linker leaves Size == 0

	path := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, keepZeroVirtualSize: true, data: secData},
	})

	f, err := pe.Open(path)
	if err != nil {
		t.Fatalf("pe.Open: %v", err)
	}
	defer f.Close()

	got, err := parseImportedLibraries(f)
	if err != nil {
		t.Fatalf("parseImportedLibraries failed: %v", err)
	}
	if len(got) != len(dlls) || got[0] != dlls[0] || got[1] != dlls[1] {
		t.Fatalf("got imports %v, want %v", got, dlls)
	}
}

func TestRun_ExitCodes(t *testing.T) {
	var outBuf, errBuf bytes.Buffer
	if code := run(nil, &outBuf, &errBuf); code != 2 {
		t.Fatalf("missing args: got exit %d, want 2", code)
	}

	outBuf.Reset()
	errBuf.Reset()
	if code := run([]string{filepath.Join(t.TempDir(), "does-not-exist.dll")}, &outBuf, &errBuf); code != 1 {
		t.Fatalf("missing file: got exit %d, want 1", code)
	}

	secData, impDir := buildImportSection(0x2000, []string{"KERNEL32.dll", "WS2_32.dll"})
	okPath := buildSyntheticPE(t, true, impDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: secData},
	})
	outBuf.Reset()
	errBuf.Reset()
	if code := run([]string{okPath}, &outBuf, &errBuf); code != 0 {
		t.Fatalf("valid OS-only PE: got exit %d, want 0 (stderr=%s)", code, errBuf.String())
	}

	badData, badDir := buildImportSection(0x2000, []string{"KERNEL32.dll", "libwinpthread-1.dll"})
	badPath := buildSyntheticPE(t, true, badDir, []syntheticSection{
		{name: ".idata", virtualAddr: 0x2000, data: badData},
	})
	outBuf.Reset()
	errBuf.Reset()
	if code := run([]string{badPath}, &outBuf, &errBuf); code != 1 {
		t.Fatalf("forbidden MinGW PE: got exit %d, want 1", code)
	}
}
