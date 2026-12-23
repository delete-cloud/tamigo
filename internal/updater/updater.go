package updater

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LatestReleaseAPIURL is the GitHub Releases API endpoint for stable Tamigo releases.
const LatestReleaseAPIURL = "https://api.github.com/repos/delete-cloud/tamigo/releases/latest"

// ReleaseSigningPublicKeyHex optionally pins an Ed25519 publisher public key
// (64 hex chars). When non-empty, FetchAndVerifyChecksums requires a matching
// SHA256SUMS.txt.sig detached signature verified against this key.
var ReleaseSigningPublicKeyHex = ""

const (
	// MaxAssetDownloadBytes bounds installer downloads to prevent unbounded disk writes.
	MaxAssetDownloadBytes int64 = 512 << 20 // 512 MiB
	// MaxMCPBinaryBytes bounds extracted tamigo-mcp binaries.
	MaxMCPBinaryBytes int64 = 64 << 20 // 64 MiB
	// MaxArchiveScanBytes bounds total decompressed bytes scanned in a .tar.gz archive.
	MaxArchiveScanBytes int64 = 128 << 20 // 128 MiB
	// MaxArchiveEntries bounds the number of tar headers inspected in a .tar.gz archive.
	MaxArchiveEntries = 64
	// MaxMetadataBytes bounds GitHub JSON, SHA256SUMS.txt, and signature responses.
	MaxMetadataBytes int64 = 1 << 20 // 1 MiB
)

// ProgressStage identifies the current step of an in-app update.
type ProgressStage string

const (
	StageIdle        ProgressStage = ""
	StageChecksums   ProgressStage = "checksums"
	StageDownloading ProgressStage = "downloading"
	StageVerifying   ProgressStage = "verifying"
	StageInstalling  ProgressStage = "installing"
)

// ReleaseInfo summarizes a checked GitHub release and its verified platform assets.
type ReleaseInfo struct {
	CurrentVersion  string
	LatestVersion   string
	TagName         string
	ReleaseURL      string
	ReleaseNotes    string
	UpdateAvailable bool

	AssetName          string
	AssetURL           string
	AssetSize          int64
	MCPAssetName       string
	MCPAssetURL        string
	ChecksumsURL       string
	ChecksumsSigURL    string
	PublisherKeyPinned bool
}

type githubAssetPayload struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type githubReleasePayload struct {
	TagName    string               `json:"tag_name"`
	HTMLURL    string               `json:"html_url"`
	Body       string               `json:"body"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubAssetPayload `json:"assets"`
}

// CheckLatestRelease queries apiURL (defaulting to LatestReleaseAPIURL) and
// resolves platform assets for the running OS/architecture.
func CheckLatestRelease(ctx context.Context, client *http.Client, apiURL, currentVersion string) (ReleaseInfo, error) {
	return CheckLatestReleaseForPlatform(ctx, client, apiURL, currentVersion, runtime.GOOS, runtime.GOARCH)
}

// CheckLatestReleaseForPlatform queries apiURL and matches release assets for goos/goarch.
func CheckLatestReleaseForPlatform(ctx context.Context, client *http.Client, apiURL, currentVersion, goos, goarch string) (ReleaseInfo, error) {
	if strings.TrimSpace(apiURL) == "" {
		apiURL = LatestReleaseAPIURL
	}
	parsedAPI, err := url.Parse(apiURL)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("updater: invalid update check URL %q", apiURL)
	}
	allowLoopbackHost := loopbackOrigin(parsedAPI)
	if allowLoopbackHost == "" {
		if parsedAPI.Scheme != "https" || !strings.EqualFold(parsedAPI.Hostname(), "api.github.com") {
			return ReleaseInfo{}, fmt.Errorf("updater: untrusted release API URL %q", apiURL)
		}
	}

	httpClient := secureHTTPClient(client, allowLoopbackHost, 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("updater: build update request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Tamigo/"+strings.TrimPrefix(strings.TrimSpace(currentVersion), "v"))

	resp, err := httpClient.Do(req)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("updater: fetch latest release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return ReleaseInfo{}, fmt.Errorf("updater: update check returned HTTP %d", resp.StatusCode)
	}

	body, err := readBoundedMetadata(resp.Body, MaxMetadataBytes)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("updater: read update response: %w", err)
	}
	var payload githubReleasePayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return ReleaseInfo{}, fmt.Errorf("updater: decode update response: %w", err)
	}
	tagName := strings.TrimSpace(payload.TagName)
	latest := strings.TrimPrefix(tagName, "v")
	if latest == "" {
		return ReleaseInfo{}, fmt.Errorf("updater: release response missing tag_name")
	}
	cur := strings.TrimPrefix(strings.TrimSpace(currentVersion), "v")

	relURL := strings.TrimSpace(payload.HTMLURL)
	if !IsAllowedReleaseURL(relURL) {
		relURL = ""
	}

	wantAsset, wantMCP := ExpectedAssetNames(latest, goos, goarch)
	info := ReleaseInfo{
		CurrentVersion:     cur,
		LatestVersion:      latest,
		TagName:            tagName,
		ReleaseURL:         relURL,
		ReleaseNotes:       trimReleaseNotes(payload.Body),
		UpdateAvailable:    !payload.Draft && !payload.Prerelease && CompareSemver(latest, cur) > 0,
		PublisherKeyPinned: strings.TrimSpace(ReleaseSigningPublicKeyHex) != "",
	}

	for _, a := range payload.Assets {
		name := strings.TrimSpace(a.Name)
		dl := strings.TrimSpace(a.BrowserDownloadURL)
		if name == "" || dl == "" || !isAllowedDownloadURL(dl, tagName, name, allowLoopbackHost) {
			continue
		}
		switch name {
		case "SHA256SUMS.txt":
			info.ChecksumsURL = dl
		case "SHA256SUMS.txt.sig":
			info.ChecksumsSigURL = dl
		case wantAsset:
			if wantAsset != "" {
				info.AssetName = name
				info.AssetURL = dl
				info.AssetSize = a.Size
			}
		case wantMCP:
			if wantMCP != "" {
				info.MCPAssetName = name
				info.MCPAssetURL = dl
			}
		}
	}

	return info, nil
}

// ExpectedAssetNames returns the canonical release archive names for version/goos/goarch.
func ExpectedAssetNames(version, goos, goarch string) (appAsset, mcpAsset string) {
	v := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if v == "" {
		return "", ""
	}
	switch goos {
	case "darwin":
		switch goarch {
		case "arm64":
			return fmt.Sprintf("tamigo-%s-macos-arm64.dmg", v), fmt.Sprintf("tamigo-mcp-%s-darwin-universal.tar.gz", v)
		case "amd64":
			return fmt.Sprintf("tamigo-%s-macos-x64.dmg", v), fmt.Sprintf("tamigo-mcp-%s-darwin-universal.tar.gz", v)
		}
	case "linux":
		if goarch == "amd64" {
			return fmt.Sprintf("tamigo-%s-linux-amd64.tar.gz", v), fmt.Sprintf("tamigo-mcp-%s-linux-amd64.tar.gz", v)
		}
	case "windows":
		if goarch == "amd64" {
			return fmt.Sprintf("tamigo-%s-windows-amd64.zip", v), fmt.Sprintf("tamigo-mcp-%s-windows-amd64.zip", v)
		}
	}
	return "", ""
}

// IsAllowedReleaseURL reports whether raw points to the official Tamigo GitHub releases page.
func IsAllowedReleaseURL(raw string) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	if !strings.EqualFold(u.Hostname(), "github.com") {
		return false
	}
	return strings.HasPrefix(u.Path, "/delete-cloud/tamigo/releases/") ||
		strings.HasPrefix(u.Path, "/delete-cloud/tamio-mygo/releases/")
}

func isAllowedDownloadURL(raw, tagName, assetName, loopbackHost string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if loopbackHost != "" && u.Scheme == "http" && u.Host == loopbackHost {
		return true
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Hostname(), "github.com") {
		return false
	}
	wantSuffix := "/releases/download/" + tagName + "/" + assetName
	return u.Path == "/delete-cloud/tamigo"+wantSuffix ||
		u.Path == "/delete-cloud/tamio-mygo"+wantSuffix
}

func isAllowedRedirectHost(host, loopbackHost string) bool {
	if loopbackHost != "" && host == loopbackHost {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if idx := strings.LastIndexByte(h, ':'); idx > 0 {
		h = h[:idx]
	}
	switch h {
	case "api.github.com",
		"github.com",
		"objects.githubusercontent.com",
		"release-assets.githubusercontent.com",
		"github-releases.githubusercontent.com":
		return true
	default:
		return false
	}
}

func loopbackOrigin(u *url.URL) string {
	if u == nil || u.Scheme != "http" {
		return ""
	}
	host := u.Hostname()
	if host == "localhost" {
		return u.Host
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return u.Host
	}
	return ""
}

func readBoundedMetadata(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded maximum allowed size of %d bytes", limit)
	}
	return data, nil
}

// trimReleaseNotes truncates release notes cleanly on a UTF-8 rune boundary.
func trimReleaseNotes(body string) string {
	trimmed := strings.TrimSpace(body)
	const maxRunes = 400
	if utf8.RuneCountInString(trimmed) <= maxRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

// ParseSHA256Sums parses a standard SHA256SUMS.txt file into a map[filename]hexHash,
// rejecting path traversal names and duplicate conflicting entries.
func ParseSHA256Sums(content string) (map[string]string, error) {
	sums := make(map[string]string)
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hashHex := strings.ToLower(strings.TrimSpace(fields[0]))
		if len(hashHex) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hashHex); err != nil {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		if name == "" || strings.ContainsAny(name, `/\`) {
			continue
		}
		if prev, exists := sums[name]; exists {
			if prev != hashHex {
				return nil, fmt.Errorf("updater: ambiguous duplicate checksum entry for %q", name)
			}
			continue
		}
		sums[name] = hashHex
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("updater: scan checksums: %w", err)
	}
	if len(sums) == 0 {
		return nil, fmt.Errorf("updater: checksums file contains no valid sha256 entries")
	}
	return sums, nil
}

// VerifyManifestSignature verifies a detached Ed25519 signature (raw 64 bytes,
// base64, or hex) over manifestBytes using pubKeyHex (64 hex chars).
func VerifyManifestSignature(manifestBytes, sigBytes []byte, pubKeyHex string) error {
	pubRaw, err := hex.DecodeString(strings.TrimSpace(pubKeyHex))
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return fmt.Errorf("updater: invalid pinned Ed25519 public key")
	}
	sig, err := decodeEd25519Signature(sigBytes)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pubRaw), manifestBytes, sig) {
		return fmt.Errorf("updater: release manifest Ed25519 signature verification failed")
	}
	return nil
}

func decodeEd25519Signature(raw []byte) ([]byte, error) {
	if len(raw) == ed25519.SignatureSize {
		return raw, nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if b, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	if b, err := hex.DecodeString(trimmed); err == nil && len(b) == ed25519.SignatureSize {
		return b, nil
	}
	return nil, fmt.Errorf("updater: unsupported signature encoding (expected 64-byte raw, base64, or hex Ed25519 signature)")
}

// FetchChecksums downloads SHA256SUMS.txt (and verifies SHA256SUMS.txt.sig when
// ReleaseSigningPublicKeyHex is configured) and returns the parsed checksum map.
func FetchChecksums(ctx context.Context, client *http.Client, checksumsURL, sigURL string) (map[string]string, error) {
	u, _ := url.Parse(checksumsURL)
	loopback := loopbackOrigin(u)
	dlClient := secureHTTPClient(client, loopback, 30*time.Second)

	rawManifest, err := fetchBoundedBytes(ctx, dlClient, checksumsURL, MaxMetadataBytes)
	if err != nil {
		return nil, fmt.Errorf("updater: fetch checksums: %w", err)
	}

	if pubHex := strings.TrimSpace(ReleaseSigningPublicKeyHex); pubHex != "" {
		if strings.TrimSpace(sigURL) == "" {
			return nil, fmt.Errorf("updater: release is missing required SHA256SUMS.txt.sig signature")
		}
		sigBytes, err := fetchBoundedBytes(ctx, dlClient, sigURL, MaxMetadataBytes)
		if err != nil {
			return nil, fmt.Errorf("updater: fetch manifest signature: %w", err)
		}
		if err := VerifyManifestSignature(rawManifest, sigBytes, pubHex); err != nil {
			return nil, err
		}
	}

	sums, err := ParseSHA256Sums(string(rawManifest))
	if err != nil {
		return nil, err
	}
	return sums, nil
}

func fetchBoundedBytes(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Tamigo-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return readBoundedMetadata(resp.Body, limit)
}

// DownloadAndVerify streams downloadURL to destPath while computing SHA-256 and
// verifying it matches expectedSHA256. Any error or mismatch deletes destPath.
func DownloadAndVerify(
	ctx context.Context,
	client *http.Client,
	downloadURL, expectedSHA256, destPath string,
	maxBytes int64,
	onProgress func(downloaded, total int64),
) error {
	wantHex := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if len(wantHex) != 64 {
		return fmt.Errorf("updater: invalid expected SHA-256 %q", expectedSHA256)
	}
	if _, err := hex.DecodeString(wantHex); err != nil {
		return fmt.Errorf("updater: invalid expected SHA-256 hex: %w", err)
	}
	if maxBytes <= 0 {
		maxBytes = MaxAssetDownloadBytes
	}

	u, _ := url.Parse(downloadURL)
	loopback := loopbackOrigin(u)
	dlClient := secureHTTPClient(client, loopback, 10*time.Minute)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return fmt.Errorf("updater: build download request: %w", err)
	}
	req.Header.Set("User-Agent", "Tamigo-Updater")

	resp, err := dlClient.Do(req)
	if err != nil {
		return fmt.Errorf("updater: download asset: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("updater: download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return fmt.Errorf("updater: asset size %d exceeds maximum %d bytes", resp.ContentLength, maxBytes)
	}

	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("updater: create download file: %w", err)
	}
	cleanup := true
	defer func() {
		_ = f.Close()
		if cleanup {
			_ = os.Remove(destPath)
		}
	}()

	hasher := sha256.New()
	writer := io.MultiWriter(f, hasher)
	buf := make([]byte, 64*1024)
	var downloaded int64
	total := resp.ContentLength
	var lastReport time.Time

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("updater: download canceled: %w", err)
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			downloaded += int64(n)
			if downloaded > maxBytes {
				return fmt.Errorf("updater: download exceeded limit of %d bytes", maxBytes)
			}
			if _, wErr := writer.Write(buf[:n]); wErr != nil {
				return fmt.Errorf("updater: write download: %w", wErr)
			}
			if onProgress != nil && (time.Since(lastReport) >= 100*time.Millisecond || readErr == io.EOF) {
				lastReport = time.Now()
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("updater: read download stream: %w", readErr)
		}
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("updater: flush download file: %w", err)
	}

	gotHex := hex.EncodeToString(hasher.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) != 1 {
		return fmt.Errorf("updater: SHA-256 mismatch (got %s, want %s)", gotHex, wantHex)
	}
	cleanup = false
	return nil
}

func secureHTTPClient(base *http.Client, loopbackHost string, defaultTimeout time.Duration) *http.Client {
	var cp http.Client
	var baseCheck func(*http.Request, []*http.Request) error
	if base != nil {
		cp = *base
		baseCheck = base.CheckRedirect
	} else {
		cp = http.Client{Timeout: defaultTimeout}
	}
	requireHTTPS := loopbackHost == ""
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("updater: too many redirects")
		}
		if requireHTTPS && req.URL.Scheme != "https" {
			return fmt.Errorf("updater: refused insecure redirect to %s", req.URL.Scheme)
		}
		if !isAllowedRedirectHost(req.URL.Host, loopbackHost) {
			return fmt.Errorf("updater: refused redirect to untrusted host %q", req.URL.Host)
		}
		if baseCheck != nil {
			return baseCheck(req, via)
		}
		return nil
	}
	return &cp
}

// ExtractTarGzBinary extracts the regular file named targetName from a .tar.gz
// archive and writes it atomically to destPath with 0755 permissions, enforcing
// aggregate decompressed byte and entry count budgets and context cancellation.
func ExtractTarGzBinary(ctx context.Context, archivePath, targetName, destPath string, maxBytes int64) error {
	if strings.TrimSpace(targetName) == "" || strings.ContainsAny(targetName, `/\`) {
		return fmt.Errorf("updater: invalid target binary name %q", targetName)
	}
	if maxBytes <= 0 {
		maxBytes = MaxMCPBinaryBytes
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("updater: open archive: %w", err)
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("updater: open gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()

	// Bound total decompressed stream bytes across all tar headers + skipped members.
	limitedStream := io.LimitReader(gz, MaxArchiveScanBytes+1)
	tr := tar.NewReader(limitedStream)
	entries := 0
	var scannedBytes int64

	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("updater: extract canceled: %w", err)
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("updater: binary %q not found in archive", targetName)
		}
		if err != nil {
			return fmt.Errorf("updater: read tar header: %w", err)
		}
		entries++
		if entries > MaxArchiveEntries {
			return fmt.Errorf("updater: archive exceeds maximum %d entries", MaxArchiveEntries)
		}
		if hdr.Size < 0 || scannedBytes+hdr.Size > MaxArchiveScanBytes {
			return fmt.Errorf("updater: archive exceeds maximum decompressed scan budget of %d bytes", MaxArchiveScanBytes)
		}
		scannedBytes += hdr.Size

		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if path.Base(hdr.Name) != targetName {
			continue
		}
		if hdr.Size > maxBytes {
			return fmt.Errorf("updater: binary %q size %d exceeds limit %d", targetName, hdr.Size, maxBytes)
		}

		dstDir := filepath.Dir(destPath)
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return fmt.Errorf("updater: create binary dir: %w", err)
		}
		tmp, err := os.CreateTemp(dstDir, "."+targetName+".new-*")
		if err != nil {
			return fmt.Errorf("updater: create temp binary: %w", err)
		}
		tmpPath := tmp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpPath)
			}
		}()

		written, copyErr := io.Copy(tmp, &ctxReader{ctx: ctx, r: io.LimitReader(tr, maxBytes+1)})
		if copyErr != nil {
			_ = tmp.Close()
			return fmt.Errorf("updater: extract %q: %w", targetName, copyErr)
		}
		if written > maxBytes {
			_ = tmp.Close()
			return fmt.Errorf("updater: extracted %q exceeds limit %d", targetName, maxBytes)
		}
		if err := ctx.Err(); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("updater: extract canceled before commit: %w", err)
		}
		if err := tmp.Chmod(0o755); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("updater: chmod %q: %w", targetName, err)
		}
		if err := tmp.Close(); err != nil {
			return fmt.Errorf("updater: close temp binary: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("updater: extract canceled before commit: %w", err)
		}
		if err := os.Rename(tmpPath, destPath); err != nil {
			return fmt.Errorf("updater: replace %q: %w", destPath, err)
		}
		cleanup = false
		return nil
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if err != nil {
		return n, err
	}
	if ctxErr := c.ctx.Err(); ctxErr != nil {
		return n, ctxErr
	}
	return n, nil
}

// ResolveMacAppBundle inspects exePath and returns the enclosing .app bundle
// path when running inside a macOS application bundle (<name>.app/Contents/MacOS/<bin>).
func ResolveMacAppBundle(exePath string) (string, bool) {
	if strings.TrimSpace(exePath) == "" {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(exePath)
	if err == nil && resolved != "" {
		exePath = resolved
	}
	exePath = filepath.Clean(exePath)
	macOSDir := filepath.Dir(exePath)
	if filepath.Base(macOSDir) != "MacOS" {
		return "", false
	}
	contentsDir := filepath.Dir(macOSDir)
	if filepath.Base(contentsDir) != "Contents" {
		return "", false
	}
	appDir := filepath.Dir(contentsDir)
	if !strings.HasSuffix(appDir, ".app") {
		return "", false
	}
	st, err := os.Lstat(appDir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(contentsDir, "Info.plist")); err != nil {
		return "", false
	}
	return appDir, true
}

// CompareSemver compares two semantic version strings (with optional leading "v"
// and optional "-prerelease" suffix) per SemVer 2.0.0 §11.
func CompareSemver(a, b string) int {
	aCore, aPre := splitSemver(a)
	bCore, bPre := splitSemver(b)
	for i := 0; i < 3; i++ {
		if aCore[i] < bCore[i] {
			return -1
		}
		if aCore[i] > bCore[i] {
			return 1
		}
	}
	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "" && bPre != "":
		return 1
	case aPre != "" && bPre == "":
		return -1
	default:
		return comparePrerelease(aPre, bPre)
	}
}

func comparePrerelease(a, b string) int {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	limit := min(len(aParts), len(bParts))
	for i := 0; i < limit; i++ {
		if aParts[i] == bParts[i] {
			continue
		}
		aNum, aErr := strconv.Atoi(aParts[i])
		bNum, bErr := strconv.Atoi(bParts[i])
		switch {
		case aErr == nil && bErr == nil:
			if aNum < bNum {
				return -1
			}
			return 1
		case aErr == nil && bErr != nil:
			return -1
		case aErr != nil && bErr == nil:
			return 1
		default:
			return strings.Compare(aParts[i], bParts[i])
		}
	}
	if len(aParts) < len(bParts) {
		return -1
	}
	if len(aParts) > len(bParts) {
		return 1
	}
	return 0
}

func splitSemver(raw string) ([3]int, string) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	pre := ""
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		pre = s[dash+1:]
		s = s[:dash]
	}
	var parts [3]int
	fields := strings.Split(s, ".")
	for i := 0; i < 3 && i < len(fields); i++ {
		if n, err := strconv.Atoi(fields[i]); err == nil && n >= 0 {
			parts[i] = n
		}
	}
	return parts, pre
}
