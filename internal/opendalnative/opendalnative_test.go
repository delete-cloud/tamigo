package opendalnative_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/opendalnative"
)

func requireNativeAvailable(t *testing.T) {
	t.Helper()
	if !opendalnative.Available() {
		t.Fatalf("libtamio_opendal is unavailable; run ./scripts/build-opendal.sh or set TAMIO_OPENDAL_LIB")
	}
}

func TestOpenRejectsInvalidSchemeAndConfig(t *testing.T) {
	requireNativeAvailable(t)

	if _, err := opendalnative.Open("not-a-scheme", nil); !errors.Is(err, backup.ErrUnsupportedScheme) {
		t.Fatalf("expected ErrUnsupportedScheme, got %v", err)
	}
	if _, err := opendalnative.Open("fs", map[string]string{}); !errors.Is(err, backup.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for fs without root, got %v", err)
	}
}

func TestFSFullLifecycleAndErrors(t *testing.T) {
	requireNativeAvailable(t)

	root := t.TempDir()
	store, err := opendalnative.Open("fs", map[string]string{"root": root})
	if err != nil {
		t.Fatalf("Open(fs): %v", err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	ctx := context.Background()
	if err := store.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}

	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", []byte(`{"v":1}`)); err != nil {
		t.Fatalf("WriteIfNotExists initial: %v", err)
	}
	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", []byte(`{"v":2}`)); !errors.Is(err, backup.ErrConflict) {
		t.Fatalf("WriteIfNotExists duplicate = %v, want backup.ErrConflict", err)
	}
	gotRepo, err := store.Read(ctx, "tamio-sync/v3/repo.json")
	if err != nil || string(gotRepo) != `{"v":1}` {
		t.Fatalf("WriteIfNotExists overwrote existing file: got (%q, %v)", gotRepo, err)
	}
	if err := store.Delete(ctx, "tamio-sync/v3/repo.json"); err != nil {
		t.Fatalf("Delete repo.json: %v", err)
	}

	// Write nested snapshot + device head
	snapPath := "tamio-sync/v3/snapshots/1734180000000_devA_01J.tbk"
	snapData := []byte("TMO3\x00\x01encrypted-ciphertext-bytes")
	headPath := "tamio-sync/v3/heads/devA.json"
	headData := []byte(`{"deviceId":"devA","seq":1}`)

	if err := store.Write(ctx, snapPath, snapData); err != nil {
		t.Fatalf("Write snapshot: %v", err)
	}
	if err := store.Write(ctx, headPath, headData); err != nil {
		t.Fatalf("Write head: %v", err)
	}
	if err := store.Write(ctx, "tamio-sync/v3/empty.bin", nil); err != nil {
		t.Fatalf("Write empty: %v", err)
	}

	// Verify file actually landed on disk under root
	diskBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(snapPath)))
	if err != nil {
		t.Fatalf("ReadFile on disk: %v", err)
	}
	if !bytes.Equal(diskBytes, snapData) {
		t.Fatalf("on-disk bytes mismatch: got %q want %q", diskBytes, snapData)
	}

	// Read back exact bytes
	gotSnap, err := store.Read(ctx, snapPath)
	if err != nil {
		t.Fatalf("Read snapshot: %v", err)
	}
	if !bytes.Equal(gotSnap, snapData) {
		t.Fatalf("Read mismatch: got %q want %q", gotSnap, snapData)
	}

	gotEmpty, err := store.Read(ctx, "tamio-sync/v3/empty.bin")
	if err != nil {
		t.Fatalf("Read empty: %v", err)
	}
	if len(gotEmpty) != 0 {
		t.Fatalf("expected 0 bytes for empty object, got %d", len(gotEmpty))
	}

	// Stat verifies size and path
	meta, err := store.Stat(ctx, snapPath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if meta.Path != snapPath || meta.Size != int64(len(snapData)) || meta.IsDir {
		t.Fatalf("unexpected Stat meta: %+v", meta)
	}

	// List heads prefix
	heads, err := store.List(ctx, "tamio-sync/v3/heads/")
	if err != nil {
		t.Fatalf("List heads: %v", err)
	}
	if len(heads) != 1 || heads[0].Path != headPath || heads[0].Size != int64(len(headData)) {
		t.Fatalf("unexpected heads list: %+v", heads)
	}

	// List all under root
	all, err := store.List(ctx, "")
	if err != nil {
		t.Fatalf("List root: %v", err)
	}
	gotPaths := make([]string, len(all))
	for i, m := range all {
		gotPaths[i] = m.Path
	}
	wantPaths := []string{
		"tamio-sync/v3/empty.bin",
		headPath,
		snapPath,
	}
	sort.Strings(wantPaths)
	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("List root paths = %v, want %v", gotPaths, wantPaths)
	}

	// List missing prefix returns empty slice without error
	missingList, err := store.List(ctx, "tamio-sync/v3/does-not-exist/")
	if err != nil {
		t.Fatalf("List missing prefix: %v", err)
	}
	if len(missingList) != 0 {
		t.Fatalf("expected empty list for missing prefix, got %+v", missingList)
	}

	// Delete & assert backup.ErrNotFound
	if err := store.Delete(ctx, snapPath); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Read(ctx, snapPath); !errors.Is(err, backup.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if _, err := store.Stat(ctx, snapPath); !errors.Is(err, backup.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on Stat after delete, got %v", err)
	}

	// Reject unsafe paths fail-fast
	for _, bad := range []string{"", "/etc/passwd", "../escape", "a/../b", `a\b`} {
		if _, err := store.Read(ctx, bad); !errors.Is(err, backup.ErrInvalidPath) {
			t.Fatalf("Read(%q): expected ErrInvalidPath, got %v", bad, err)
		}
		if err := store.Write(ctx, bad, []byte("x")); !errors.Is(err, backup.ErrInvalidPath) {
			t.Fatalf("Write(%q): expected ErrInvalidPath, got %v", bad, err)
		}
	}

	// Cancelled context fails fast
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Read(cancelled, headPath); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Close is idempotent; subsequent calls fail with backup.ErrClosed
	if err := store.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := store.Check(ctx); !errors.Is(err, backup.ErrClosed) {
		t.Fatalf("expected ErrClosed after Close, got %v", err)
	}
	if _, err := store.Read(ctx, headPath); !errors.Is(err, backup.ErrClosed) {
		t.Fatalf("expected ErrClosed on Read after Close, got %v", err)
	}
}

func TestFSConcurrentOperationsRaceSafe(t *testing.T) {
	requireNativeAvailable(t)

	store, err := opendalnative.Open("fs", map[string]string{"root": t.TempDir()})
	if err != nil {
		t.Fatalf("Open(fs): %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	const workers = 8
	const iters = 6

	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters)

	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range iters {
				key := fmt.Sprintf("snapshots/w%d/item_%d.tbk", workerID, i)
				payload := []byte(fmt.Sprintf("worker=%d iter=%d", workerID, i))
				if err := store.Write(ctx, key, payload); err != nil {
					errCh <- fmt.Errorf("write %s: %w", key, err)
					return
				}
				got, err := store.Read(ctx, key)
				if err != nil {
					errCh <- fmt.Errorf("read %s: %w", key, err)
					return
				}
				if !bytes.Equal(got, payload) {
					errCh <- fmt.Errorf("mismatch %s: got %q want %q", key, got, payload)
					return
				}
				meta, err := store.Stat(ctx, key)
				if err != nil {
					errCh <- fmt.Errorf("stat %s: %w", key, err)
					return
				}
				if meta.Size != int64(len(payload)) {
					errCh <- fmt.Errorf("stat size %s: got %d want %d", key, meta.Size, len(payload))
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	listed, err := store.List(ctx, "snapshots/")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != workers*iters {
		t.Fatalf("expected %d objects, got %d", workers*iters, len(listed))
	}
}

// TestWebDAVEndToEndOverHTTP proves Go -> mygo/ffi -> Rust -> OpenDAL services-webdav
// -> custom reqwest::Client (rustls + ring + webpki-roots) works end-to-end against
// an in-process HTTP WebDAV server.
func TestWebDAVEndToEndOverHTTP(t *testing.T) {
	requireNativeAvailable(t)

	var (
		mu      sync.RWMutex
		objects = map[string][]byte{}
		modTime = map[string]time.Time{}
	)

	const wantUser, wantPass = "tamio-user", "tamio-pass"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != wantUser || pass != wantPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="tamio"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		cleanPath := strings.TrimPrefix(r.URL.Path, "/dav/")
		cleanPath = strings.TrimPrefix(cleanPath, "/dav")
		cleanPath = strings.TrimPrefix(cleanPath, "/")

		switch r.Method {
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			mu.Lock()
			if r.Header.Get("If-None-Match") == "*" {
				if _, exists := objects[cleanPath]; exists {
					mu.Unlock()
					http.Error(w, "precondition failed", http.StatusPreconditionFailed)
					return
				}
			}
			objects[cleanPath] = body
			modTime[cleanPath] = time.Now().UTC()
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			mu.RLock()
			data, exists := objects[cleanPath]
			mu.RUnlock()
			if !exists {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
			w.Header().Set("ETag", `"etag-1"`)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodHead:
			mu.RLock()
			data, exists := objects[cleanPath]
			ts := modTime[cleanPath]
			mu.RUnlock()
			if !exists {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
			w.Header().Set("ETag", `"etag-1"`)
			w.Header().Set("Last-Modified", ts.Format(http.TimeFormat))
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			mu.Lock()
			_, exists := objects[cleanPath]
			delete(objects, cleanPath)
			delete(modTime, cleanPath)
			mu.Unlock()
			if !exists {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "PROPFIND":
			depth := r.Header.Get("Depth")
			mu.RLock()
			if data, isFile := objects[cleanPath]; isFile {
				ts := modTime[cleanPath]
				mu.RUnlock()
				resp := fmt.Sprintf(
					`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getetag>"etag-1"</d:getetag><d:getlastmodified>%s</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`,
					cleanPath, len(data), ts.Format(http.TimeFormat),
				)
				w.Header().Set("Content-Type", "application/xml; charset=utf-8")
				w.WriteHeader(http.StatusMultiStatus)
				_, _ = io.WriteString(w, resp)
				return
			}
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><d:multistatus xmlns:d="DAV:">`)
			reqHref := r.URL.Path
			if !strings.HasSuffix(reqHref, "/") {
				reqHref += "/"
			}
			b.WriteString(fmt.Sprintf(`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, reqHref))
			if depth != "0" {
				prefix := cleanPath
				for k, v := range objects {
					if prefix != "" && !strings.HasPrefix(k, prefix) {
						continue
					}
					href := "/dav/" + k
					b.WriteString(fmt.Sprintf(
						`<d:response><d:href>%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getetag>"etag-1"</d:getetag></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`,
						href, len(v),
					))
				}
			}
			b.WriteString(`</d:multistatus>`)
			mu.RUnlock()
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = io.WriteString(w, b.String())
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	store, err := opendalnative.Open("webdav", map[string]string{
		"endpoint": srv.URL,
		"root":     "/dav",
		"username": wantUser,
		"password": wantPass,
	})
	if err != nil {
		t.Fatalf("Open(webdav): %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	wantPayload := []byte("tamio-webdav-e2ee-payload-v3")
	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", wantPayload); err != nil {
		t.Fatalf("WebDAV WriteIfNotExists (initial): %v", err)
	}
	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", []byte("must-not-overwrite")); !errors.Is(err, backup.ErrConflict) {
		t.Fatalf("WebDAV WriteIfNotExists (duplicate) = %v, want backup.ErrConflict", err)
	}
	got, err := store.Read(ctx, "tamio-sync/v3/repo.json")
	if err != nil {
		t.Fatalf("WebDAV Read: %v", err)
	}
	if !bytes.Equal(got, wantPayload) {
		t.Fatalf("WebDAV Read mismatch: got %q want %q", got, wantPayload)
	}

	meta, err := store.Stat(ctx, "tamio-sync/v3/repo.json")
	if err != nil {
		t.Fatalf("WebDAV Stat: %v", err)
	}
	if meta.Size != int64(len(wantPayload)) {
		t.Fatalf("WebDAV Stat size = %d, want %d", meta.Size, len(wantPayload))
	}

	listed, err := store.List(ctx, "tamio-sync/v3/")
	if err != nil {
		t.Fatalf("WebDAV List: %v", err)
	}
	if len(listed) != 1 || listed[0].Path != "tamio-sync/v3/repo.json" {
		t.Fatalf("WebDAV List unexpected: %+v", listed)
	}

	if err := store.Delete(ctx, "tamio-sync/v3/repo.json"); err != nil {
		t.Fatalf("WebDAV Delete: %v", err)
	}
	if _, err := store.Read(ctx, "tamio-sync/v3/repo.json"); !errors.Is(err, backup.ErrNotFound) {
		t.Fatalf("WebDAV Read after Delete: expected ErrNotFound, got %v", err)
	}

	// Wrong credentials must map cleanly to backup.ErrAuthFailed
	badStore, err := opendalnative.Open("webdav", map[string]string{
		"endpoint": srv.URL,
		"root":     "/dav",
		"username": wantUser,
		"password": "wrong-password",
	})
	if err != nil {
		t.Fatalf("Open(webdav bad auth): %v", err)
	}
	defer badStore.Close()
	if _, err := badStore.Read(ctx, "tamio-sync/v3/repo.json"); !errors.Is(err, backup.ErrAuthFailed) {
		t.Fatalf("WebDAV wrong auth: expected ErrAuthFailed, got %v", err)
	}
}
