package opendalnative

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
)

func TestMapStatusErrorAllCodes(t *testing.T) {
	if err := mapStatusError("read", codeOK, ""); err != nil {
		t.Fatalf("expected nil for codeOK, got %v", err)
	}

	cases := []struct {
		code int32
		want error
	}{
		{codeNotFound, backup.ErrNotFound},
		{codeConflict, backup.ErrConflict},
		{codeUnsupportedScheme, backup.ErrUnsupportedScheme},
		{codeInvalidConfig, backup.ErrInvalidConfig},
		{codeInvalidPath, backup.ErrInvalidPath},
		{codeAuthFailed, backup.ErrAuthFailed},
	}
	for _, tc := range cases {
		err := mapStatusError("stat", tc.code, "boom")
		if !errors.Is(err, tc.want) {
			t.Errorf("code %d: got %v, want errors.Is(%v)", tc.code, err, tc.want)
		}
		if !strings.Contains(err.Error(), "boom") {
			t.Errorf("code %d: error %q missing detail", tc.code, err.Error())
		}
	}

	if err := mapStatusError("write", codeIO, "timeout"); err == nil || !strings.Contains(err.Error(), "io error") {
		t.Errorf("codeIO: got %v", err)
	}
	if err := mapStatusError("write", codeInternal, "panic"); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("codeInternal: got %v", err)
	}
	if err := mapStatusError("list", codeUnsupportedOp, "recursive list unsupported"); err == nil || !errors.Is(err, errors.ErrUnsupported) || errors.Is(err, backup.ErrUnsupportedScheme) {
		t.Errorf("codeUnsupportedOp: got %v, want errors.ErrUnsupported and not ErrUnsupportedScheme", err)
	}
	if err := mapStatusError("write", 99, ""); err == nil || !strings.Contains(err.Error(), "unknown error (99)") {
		t.Errorf("unknown code: got %v", err)
	}
}

type blockingFakeBackend struct {
	readStarted chan struct{}
	releaseRead chan struct{}
	closeCalls  atomic.Int32
}

func (f *blockingFakeBackend) open(string, string) (uint64, error) { return 42, nil }
func (f *blockingFakeBackend) closeHandle(uint64)                  { f.closeCalls.Add(1) }
func (f *blockingFakeBackend) check(uint64) error                  { return nil }
func (f *blockingFakeBackend) read(uint64, string) ([]byte, error) {
	close(f.readStarted)
	<-f.releaseRead
	return []byte("ok"), nil
}
func (f *blockingFakeBackend) write(uint64, string, []byte) error            { return nil }
func (f *blockingFakeBackend) writeIfNotExists(uint64, string, []byte) error { return nil }
func (f *blockingFakeBackend) deleteObj(uint64, string) error                { return nil }
func (f *blockingFakeBackend) list(uint64, string) (string, error) {
	return "[]", nil
}
func (f *blockingFakeBackend) stat(uint64, string) (string, error) {
	return `{"path":"a","size":1}`, nil
}

func TestNativeStoreCloseDoesNotBlockOnStalledOp(t *testing.T) {
	fake := &blockingFakeBackend{
		readStarted: make(chan struct{}),
		releaseRead: make(chan struct{}),
	}
	store := newNativeStore(fake, 42, backup.SchemeWebDAV)

	readDone := make(chan error, 1)
	go func() {
		_, err := store.Read(context.Background(), "tamio-sync/v3/repo.json")
		readDone <- err
	}()
	<-fake.readStarted

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- store.Close()
	}()

	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
	case <-time.After(150 * time.Millisecond):
		close(fake.releaseRead)
		t.Fatal("Close blocked while an FFI Read was stalled")
	}

	if got := fake.closeCalls.Load(); got != 1 {
		t.Fatalf("expected closeHandle to be called once, got %d", got)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}
	if got := fake.closeCalls.Load(); got != 1 {
		t.Fatalf("second Close must be idempotent, got %d calls", got)
	}
	if err := store.Check(context.Background()); !errors.Is(err, backup.ErrClosed) {
		t.Fatalf("Check after Close: got %v, want backup.ErrClosed", err)
	}

	close(fake.releaseRead)
	if err := <-readDone; err != nil {
		t.Fatalf("in-flight Read failed unexpectedly: %v", err)
	}
}

func TestNormalizePrefix(t *testing.T) {
	good := map[string]string{
		"":                    "",
		"tamio-sync/v3/":      "tamio-sync/v3/",
		"tamio-sync/v3/heads": "tamio-sync/v3/heads",
		"a//b/":               "a/b/",
	}
	for in, want := range good {
		got, err := normalizePrefix(in)
		if err != nil {
			t.Errorf("normalizePrefix(%q) unexpected err: %v", in, err)
		}
		if got != want {
			t.Errorf("normalizePrefix(%q) = %q, want %q", in, got, want)
		}
	}

	bad := []string{"/", "/abs/", "../escape", "a/../b", `a\b`}
	for _, in := range bad {
		if got, err := normalizePrefix(in); !errors.Is(err, backup.ErrInvalidPath) {
			t.Errorf("normalizePrefix(%q) = (%q, %v), want ErrInvalidPath", in, got, err)
		}
	}
}
