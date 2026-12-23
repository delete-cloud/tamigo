package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.1.10", "0.1.9", 1},
		{"0.1.10", "0.1.9", 1},
		{"0.1.9", "v0.1.9", 0},
		{"0.1.8", "0.1.9", -1},
		{"1.0.0", "1.0.0-beta.14", 1},
		{"1.0.0-beta.14", "1.0.0", -1},
		{"1.0.0-beta.10", "1.0.0-beta.2", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
	}
	for _, tc := range cases {
		if got := CompareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckLatestReleaseAssetsURLAllowlistAndUTF8Notes(t *testing.T) {
	// Long multibyte Chinese release notes must truncate cleanly without invalid UTF-8.
	longNotes := strings.Repeat("终端颜色修复与更新功能", 60)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payload := map[string]any{
			"tag_name": "v0.2.0",
			"html_url": "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0",
			"body":     longNotes,
			"assets": []map[string]any{
				{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/SHA256SUMS.txt", "size": 256},
				{"name": "SHA256SUMS.txt.sig", "browser_download_url": srv.URL + "/SHA256SUMS.txt.sig", "size": 64},
				{"name": "tamigo-0.2.0-macos-arm64.dmg", "browser_download_url": srv.URL + "/tamigo-0.2.0-macos-arm64.dmg", "size": 1024},
				{"name": "tamigo-mcp-0.2.0-darwin-universal.tar.gz", "browser_download_url": srv.URL + "/tamigo-mcp-0.2.0-darwin-universal.tar.gz", "size": 512},
				{"name": "tamigo-0.2.0-linux-amd64.tar.gz", "browser_download_url": "https://evil.example/tamigo.tar.gz", "size": 999},
			},
		}
		_ = json.NewEncoder(w).Encode(payload)
	}))
	defer srv.Close()

	info, err := CheckLatestReleaseForPlatform(context.Background(), srv.Client(), srv.URL, "0.1.9", "darwin", "arm64")
	if err != nil {
		t.Fatalf("CheckLatestReleaseForPlatform(darwin/arm64): %v", err)
	}
	if !info.UpdateAvailable || info.LatestVersion != "0.2.0" || info.TagName != "v0.2.0" {
		t.Fatalf("unexpected update status: %+v", info)
	}
	if !utf8.ValidString(info.ReleaseNotes) || !strings.HasSuffix(info.ReleaseNotes, "…") {
		t.Fatalf("ReleaseNotes must be valid truncated UTF-8, got %q", info.ReleaseNotes)
	}
	if info.AssetName != "tamigo-0.2.0-macos-arm64.dmg" || info.AssetURL == "" || info.ChecksumsURL == "" || info.ChecksumsSigURL == "" || info.MCPAssetName != "tamigo-mcp-0.2.0-darwin-universal.tar.gz" {
		t.Fatalf("missing matched darwin/arm64 assets: %+v", info)
	}

	// Untrusted asset host for linux/amd64 must be rejected.
	linuxInfo, err := CheckLatestReleaseForPlatform(context.Background(), srv.Client(), srv.URL, "0.1.9", "linux", "amd64")
	if err != nil {
		t.Fatalf("CheckLatestReleaseForPlatform(linux/amd64): %v", err)
	}
	if linuxInfo.AssetURL != "" {
		t.Fatalf("untrusted asset URL should be rejected, got %q", linuxInfo.AssetURL)
	}

	// Non-loopback untrusted API URL must be rejected.
	if _, err := CheckLatestReleaseForPlatform(context.Background(), srv.Client(), "https://evil.example/releases/latest", "0.1.9", "darwin", "arm64"); err == nil {
		t.Fatal("expected error for untrusted release API URL")
	}

	// Canonical GitHub download path check enforces exact tag & asset filename.
	if !isAllowedDownloadURL("https://github.com/delete-cloud/tamigo/releases/download/v0.2.0/SHA256SUMS.txt", "v0.2.0", "SHA256SUMS.txt", "") {
		t.Fatal("canonical GitHub release download URL should be allowed")
	}
	if isAllowedDownloadURL("https://github.com/delete-cloud/tamigo/releases/download/v0.1.0/SHA256SUMS.txt", "v0.2.0", "SHA256SUMS.txt", "") {
		t.Fatal("mismatched tag in download URL must be rejected")
	}
}

func TestOversizedMetadataRedirectAndAmbiguousChecksumsRejected(t *testing.T) {
	// Duplicate conflicting checksum entry must fail.
	dupManifest := strings.Repeat("a", 64) + "  foo.dmg\n" + strings.Repeat("b", 64) + "  foo.dmg\n"
	if _, err := ParseSHA256Sums(dupManifest); err == nil {
		t.Fatal("expected error for ambiguous duplicate checksum entry")
	}

	// Oversized metadata (> MaxMetadataBytes) must fail explicitly instead of silently truncating.
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), int(MaxMetadataBytes)+10))
	}))
	defer bigSrv.Close()
	if _, err := FetchChecksums(context.Background(), bigSrv.Client(), bigSrv.URL, ""); err == nil {
		t.Fatal("expected oversized metadata error")
	}

	// Redirect to untrusted host must be refused.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/payload.dmg", http.StatusFound)
	}))
	defer redirSrv.Close()
	dst := filepath.Join(t.TempDir(), "out.dmg")
	if err := DownloadAndVerify(context.Background(), redirSrv.Client(), redirSrv.URL, strings.Repeat("a", 64), dst, 1<<20, nil); err == nil || !strings.Contains(err.Error(), "untrusted host") {
		t.Fatalf("expected untrusted redirect error, got: %v", err)
	}
}

func TestManifestEd25519SignatureVerification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	pubHex := hex.EncodeToString(pub)
	manifest := []byte(strings.Repeat("f", 64) + "  tamigo-0.2.0-macos-arm64.dmg\n")
	sig := ed25519.Sign(priv, manifest)
	sigB64 := []byte(base64.StdEncoding.EncodeToString(sig))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write(manifest)
		case "/SHA256SUMS.txt.sig":
			_, _ = w.Write(sigB64)
		case "/bad.sig":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, ed25519.SignatureSize))))
		}
	}))
	defer srv.Close()

	prev := ReleaseSigningPublicKeyHex
	ReleaseSigningPublicKeyHex = pubHex
	defer func() { ReleaseSigningPublicKeyHex = prev }()

	// Valid signature passes.
	sums, err := FetchChecksums(context.Background(), srv.Client(), srv.URL+"/SHA256SUMS.txt", srv.URL+"/SHA256SUMS.txt.sig")
	if err != nil || sums["tamigo-0.2.0-macos-arm64.dmg"] == "" {
		t.Fatalf("expected verified manifest, got sums=%v err=%v", sums, err)
	}
	// Missing signature fails when pinned.
	if _, err := FetchChecksums(context.Background(), srv.Client(), srv.URL+"/SHA256SUMS.txt", ""); err == nil {
		t.Fatal("expected error when signature URL is missing with pinned key")
	}
	// Bad signature fails.
	if _, err := FetchChecksums(context.Background(), srv.Client(), srv.URL+"/SHA256SUMS.txt", srv.URL+"/bad.sig"); err == nil {
		t.Fatal("expected error on invalid Ed25519 signature")
	}
}

func TestDownloadAndVerifySHA256AndExtractTarGz(t *testing.T) {
	// Build a valid .tar.gz containing a decoy symlink plus the real tamigo-mcp regular file.
	var archiveBuf bytes.Buffer
	gzw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gzw)
	_ = tw.WriteHeader(&tar.Header{
		Name:     "tamigo-mcp",
		Typeflag: tar.TypeSymlink,
		Linkname: "/etc/passwd",
	})
	binContent := []byte("#!/bin/sh\necho tamigo-mcp-v0.2.0\n")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "bin/tamigo-mcp",
		Mode:     0o755,
		Size:     int64(len(binContent)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("WriteHeader: %v", err)
	}
	if _, err := tw.Write(binContent); err != nil {
		t.Fatalf("Write tar body: %v", err)
	}
	_ = tw.Close()
	_ = gzw.Close()

	archiveBytes := archiveBuf.Bytes()
	sum := sha256.Sum256(archiveBytes)
	wantHash := hex.EncodeToString(sum[:])

	sumsBody := wantHash + "  tamigo-mcp-0.2.0-darwin-universal.tar.gz\n" +
		strings.Repeat("a", 64) + "  ../escape.bin\n"
	parsed, err := ParseSHA256Sums(sumsBody)
	if err != nil {
		t.Fatalf("ParseSHA256Sums: %v", err)
	}
	if parsed["tamigo-mcp-0.2.0-darwin-universal.tar.gz"] != wantHash {
		t.Fatalf("parsed hash mismatch: %+v", parsed)
	}
	if _, hasEscape := parsed["../escape.bin"]; hasEscape {
		t.Fatal("path traversal filename must be rejected by ParseSHA256Sums")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sumsBody))
		case "/mcp.tar.gz":
			_, _ = w.Write(archiveBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	fetchedSums, err := FetchChecksums(context.Background(), srv.Client(), srv.URL+"/SHA256SUMS.txt", "")
	if err != nil {
		t.Fatalf("FetchChecksums: %v", err)
	}
	if fetchedSums["tamigo-mcp-0.2.0-darwin-universal.tar.gz"] != wantHash {
		t.Fatalf("fetched hash mismatch: %+v", fetchedSums)
	}

	// Wrong hash must fail and delete the destination file.
	badDst := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := DownloadAndVerify(context.Background(), srv.Client(), srv.URL+"/mcp.tar.gz", strings.Repeat("0", 64), badDst, 1<<20, nil); err == nil {
		t.Fatal("expected SHA-256 mismatch error")
	}
	if _, statErr := os.Stat(badDst); !os.IsNotExist(statErr) {
		t.Fatalf("corrupted download must be removed on mismatch, statErr=%v", statErr)
	}

	// Valid hash succeeds and extracts only the regular file (ignoring symlink decoy).
	goodDst := filepath.Join(t.TempDir(), "good.tar.gz")
	var progressCalls int
	if err := DownloadAndVerify(context.Background(), srv.Client(), srv.URL+"/mcp.tar.gz", wantHash, goodDst, 1<<20, func(_, _ int64) {
		progressCalls++
	}); err != nil {
		t.Fatalf("DownloadAndVerify(valid): %v", err)
	}
	if progressCalls == 0 {
		t.Fatal("expected at least one progress callback")
	}

	extractedDst := filepath.Join(t.TempDir(), "bin", "tamigo-mcp")
	if err := ExtractTarGzBinary(context.Background(), goodDst, "tamigo-mcp", extractedDst, 1<<20); err != nil {
		t.Fatalf("ExtractTarGzBinary: %v", err)
	}
	gotBin, err := os.ReadFile(extractedDst)
	if err != nil {
		t.Fatalf("ReadFile(extracted): %v", err)
	}
	if !bytes.Equal(gotBin, binContent) {
		t.Fatalf("extracted binary mismatch: got %q", gotBin)
	}

	// Canceled context must abort extraction cleanly and not leave destPath behind.
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	canceledDst := filepath.Join(t.TempDir(), "bin", "tamigo-mcp-canceled")
	if err := ExtractTarGzBinary(cCtx, goodDst, "tamigo-mcp", canceledDst, 1<<20); err == nil {
		t.Fatal("expected cancellation error")
	}
	if _, statErr := os.Stat(canceledDst); !os.IsNotExist(statErr) {
		t.Fatalf("canceled extraction must not create destination file, statErr=%v", statErr)
	}

	// Mid-copy cancellation via ctxReader must abort promptly and clean up.
	var bigBuf bytes.Buffer
	bigGW := gzip.NewWriter(&bigBuf)
	bigTW := tar.NewWriter(bigGW)
	bigPayload := bytes.Repeat([]byte("A"), 256*1024)
	_ = bigTW.WriteHeader(&tar.Header{Name: "tamigo-mcp", Mode: 0o755, Size: int64(len(bigPayload)), Typeflag: tar.TypeReg})
	_, _ = bigTW.Write(bigPayload)
	_ = bigTW.Close()
	_ = bigGW.Close()
	bigArchive := filepath.Join(t.TempDir(), "big.tar.gz")
	if err := os.WriteFile(bigArchive, bigBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	midCtx, midCancel := context.WithCancel(context.Background())
	defer midCancel()
	// Verify ctxReader stops mid-stream once canceled.
	cr := &ctxReader{ctx: midCtx, r: bytes.NewReader(bigPayload)}
	buf := make([]byte, 1024)
	if n, err := cr.Read(buf); err != nil || n != 1024 {
		t.Fatalf("first ctxReader read = (%d, %v), want (1024, nil)", n, err)
	}
	midCancel()
	if _, err := cr.Read(buf); err == nil {
		t.Fatal("expected ctxReader to fail immediately after cancellation")
	}
}

func TestResolveMacAppBundle(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "Tamigo.app")
	macOSDir := filepath.Join(appDir, "Contents", "MacOS")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	exe := filepath.Join(macOSDir, "Tamigo")
	if err := os.WriteFile(exe, []byte("bin"), 0o755); err != nil {
		t.Fatalf("WriteFile(exe): %v", err)
	}
	if _, ok := ResolveMacAppBundle(exe); ok {
		t.Fatal("bundle without Info.plist must be rejected")
	}
	if err := os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), []byte("<plist/>"), 0o644); err != nil {
		t.Fatalf("WriteFile(plist): %v", err)
	}
	got, ok := ResolveMacAppBundle(exe)
	if !ok {
		t.Fatal("expected valid .app bundle resolution")
	}
	resolvedApp, _ := filepath.EvalSymlinks(appDir)
	if got != resolvedApp && got != appDir {
		t.Fatalf("ResolveMacAppBundle = %q, want %q", got, resolvedApp)
	}
	if _, ok := ResolveMacAppBundle(filepath.Join(root, "tamio")); ok {
		t.Fatal("non-bundle executable must return ok=false")
	}
}
