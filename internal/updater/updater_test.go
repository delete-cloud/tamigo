package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestCheckLatestReleaseAssetsAndURLAllowlist(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payload := map[string]any{
			"tag_name": "v0.2.0",
			"html_url": "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0",
			"body":     "Bug fixes and in-app updater.",
			"assets": []map[string]any{
				{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/SHA256SUMS.txt", "size": 256},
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
	if !info.UpdateAvailable || info.LatestVersion != "0.2.0" {
		t.Fatalf("unexpected update status: %+v", info)
	}
	if info.AssetName != "tamigo-0.2.0-macos-arm64.dmg" || info.AssetURL == "" || info.ChecksumsURL == "" || info.MCPAssetName != "tamigo-mcp-0.2.0-darwin-universal.tar.gz" {
		t.Fatalf("missing matched darwin/arm64 assets: %+v", info)
	}
	if info.ReleaseURL != "https://github.com/delete-cloud/tamigo/releases/tag/v0.2.0" {
		t.Fatalf("unexpected ReleaseURL: %q", info.ReleaseURL)
	}

	// Untrusted asset host for linux/amd64 must be rejected.
	linuxInfo, err := CheckLatestReleaseForPlatform(context.Background(), srv.Client(), srv.URL, "0.1.9", "linux", "amd64")
	if err != nil {
		t.Fatalf("CheckLatestReleaseForPlatform(linux/amd64): %v", err)
	}
	if linuxInfo.AssetURL != "" {
		t.Fatalf("untrusted asset URL should be rejected, got %q", linuxInfo.AssetURL)
	}
}

func TestDownloadAndVerifySHA256AndExtractTarGz(t *testing.T) {
	// Build a valid .tar.gz containing tamigo-mcp.
	var archiveBuf bytes.Buffer
	gzw := gzip.NewWriter(&archiveBuf)
	tw := tar.NewWriter(gzw)
	binContent := []byte("#!/bin/sh\necho tamigo-mcp-v0.2.0\n")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "tamigo-mcp",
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

	fetchedSums, err := FetchChecksums(context.Background(), srv.Client(), srv.URL+"/SHA256SUMS.txt")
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

	// Valid hash succeeds and extracts cleanly.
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
	if err := ExtractTarGzBinary(goodDst, "tamigo-mcp", extractedDst, 1<<20); err != nil {
		t.Fatalf("ExtractTarGzBinary: %v", err)
	}
	gotBin, err := os.ReadFile(extractedDst)
	if err != nil {
		t.Fatalf("ReadFile(extracted): %v", err)
	}
	if !bytes.Equal(gotBin, binContent) {
		t.Fatalf("extracted binary mismatch: got %q", gotBin)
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
	// Missing Info.plist -> false.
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
