// Package opendalnative exposes Tamio's cross-platform Apache OpenDAL native
// storage backend implementing backup.ObjectStore.
//
// On desktop (macOS, Linux, Windows), it loads libtamio_opendal via mygo/ffi
// (purego, CGO_ENABLED=0). On iOS and Android, it bridges through the
// //mygo:native mobilebridge module wrapping TamioOpenDAL.xcframework (iOS)
// and 16 KB page-aligned libtamio_opendal.so + JNI (Android).
package opendalnative

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
)

// C ABI status codes matching internal/opendalnative/desktopffi/rust/include/tamio_opendal.h.
const (
	codeOK                int32 = 0
	codeNotFound          int32 = 1
	codeConflict          int32 = 2
	codeUnsupportedScheme int32 = 3
	codeInvalidConfig     int32 = 4
	codeInvalidPath       int32 = 5
	codeAuthFailed        int32 = 6
	codeIO                int32 = 7
	codeInternal          int32 = 8
	codeUnsupportedOp     int32 = 9
)

// ErrUnavailable indicates the native OpenDAL library cannot be loaded on this
// host/build (for example, when libtamio_opendal has not been built yet).
var ErrUnavailable = errors.New("opendalnative: native library unavailable")

// nativeBackend is the internal transport implemented per platform family
// (mygo/ffi on desktop, //mygo:native mobilebridge on iOS/Android).
type nativeBackend interface {
	open(scheme, configJSON string) (uint64, error)
	closeHandle(handle uint64)
	check(handle uint64) error
	read(handle uint64, path string) ([]byte, error)
	write(handle uint64, path string, data []byte) error
	writeIfNotExists(handle uint64, path string, data []byte) error
	deleteObj(handle uint64, path string) error
	list(handle uint64, prefix string) (string, error)
	stat(handle uint64, path string) (string, error)
}

// Available reports whether the native Apache OpenDAL runtime is loadable in
// the current process.
func Available() bool {
	_, err := loadBackend()
	return err == nil
}

// Open creates a new OpenDAL-backed backup.ObjectStore for scheme and opts.
func Open(scheme string, opts map[string]string) (backup.ObjectStore, error) {
	parsed, err := backup.ParseScheme(scheme)
	if err != nil {
		return nil, err
	}

	be, err := loadBackend()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	if opts == nil {
		opts = map[string]string{}
	}
	rawCfg, err := json.Marshal(opts)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal config: %w", backup.ErrInvalidConfig, err)
	}

	handle, err := be.open(string(parsed), string(rawCfg))
	if err != nil {
		return nil, err
	}
	if handle == 0 {
		return nil, fmt.Errorf("opendalnative: native open returned handle 0 for scheme %q", parsed)
	}

	return newNativeStore(be, handle, parsed), nil
}

func mapStatusError(op string, code int32, msg string) error {
	if code == codeOK {
		return nil
	}
	detail := strings.TrimSpace(msg)
	if detail == "" {
		detail = fmt.Sprintf("status code %d", code)
	}
	switch code {
	case codeNotFound:
		return fmt.Errorf("%w: %s: %s", backup.ErrNotFound, op, detail)
	case codeConflict:
		return fmt.Errorf("%w: %s: %s", backup.ErrConflict, op, detail)
	case codeUnsupportedScheme:
		return fmt.Errorf("%w: %s: %s", backup.ErrUnsupportedScheme, op, detail)
	case codeInvalidConfig:
		return fmt.Errorf("%w: %s: %s", backup.ErrInvalidConfig, op, detail)
	case codeInvalidPath:
		return fmt.Errorf("%w: %s: %s", backup.ErrInvalidPath, op, detail)
	case codeAuthFailed:
		return fmt.Errorf("%w: %s: %s", backup.ErrAuthFailed, op, detail)
	case codeIO:
		return fmt.Errorf("opendalnative: %s io error: %s", op, detail)
	case codeInternal:
		return fmt.Errorf("opendalnative: %s internal error: %s", op, detail)
	case codeUnsupportedOp:
		return fmt.Errorf("opendalnative: %s %w: %s", op, errors.ErrUnsupported, detail)
	default:
		return fmt.Errorf("opendalnative: %s unknown error (%d): %s", op, code, detail)
	}
}

func normalizePrefix(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	trailingSlash := strings.HasSuffix(raw, "/")
	cleaned, err := backup.NormalizeObjectPath(strings.TrimSuffix(raw, "/"))
	if err != nil {
		return "", err
	}
	if trailingSlash {
		return cleaned + "/", nil
	}
	return cleaned, nil
}

type nativeStore struct {
	be     nativeBackend
	handle atomic.Uint64
	scheme backup.Scheme
	closed atomic.Bool
}

func newNativeStore(be nativeBackend, handle uint64, scheme backup.Scheme) *nativeStore {
	s := &nativeStore{
		be:     be,
		scheme: scheme,
	}
	s.handle.Store(handle)
	return s
}

func (s *nativeStore) acquire(ctx context.Context) (uint64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if s.closed.Load() {
		return 0, backup.ErrClosed
	}
	h := s.handle.Load()
	if h == 0 || s.closed.Load() {
		return 0, backup.ErrClosed
	}
	return h, nil
}

func (s *nativeStore) Check(ctx context.Context) error {
	h, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	return s.be.check(h)
}

func (s *nativeStore) Read(ctx context.Context, objectPath string) ([]byte, error) {
	norm, err := backup.NormalizeObjectPath(objectPath)
	if err != nil {
		return nil, err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	return s.be.read(h, norm)
}

func (s *nativeStore) Write(ctx context.Context, objectPath string, data []byte) error {
	norm, err := backup.NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	return s.be.write(h, norm, data)
}

func (s *nativeStore) WriteIfNotExists(ctx context.Context, objectPath string, data []byte) error {
	norm, err := backup.NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	return s.be.writeIfNotExists(h, norm, data)
}

func (s *nativeStore) Delete(ctx context.Context, objectPath string) error {
	norm, err := backup.NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	return s.be.deleteObj(h, norm)
}

func (s *nativeStore) List(ctx context.Context, prefix string) ([]backup.ObjectMeta, error) {
	norm, err := normalizePrefix(prefix)
	if err != nil {
		return nil, err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}

	raw, err := s.be.list(h, norm)
	if err != nil {
		return nil, err
	}
	var metas []backup.ObjectMeta
	if err := json.Unmarshal([]byte(raw), &metas); err != nil {
		return nil, fmt.Errorf("opendalnative: decode list JSON: %w", err)
	}
	if metas == nil {
		metas = []backup.ObjectMeta{}
	}
	return metas, nil
}

func (s *nativeStore) Stat(ctx context.Context, objectPath string) (backup.ObjectMeta, error) {
	norm, err := backup.NormalizeObjectPath(objectPath)
	if err != nil {
		return backup.ObjectMeta{}, err
	}
	h, err := s.acquire(ctx)
	if err != nil {
		return backup.ObjectMeta{}, err
	}

	raw, err := s.be.stat(h, norm)
	if err != nil {
		return backup.ObjectMeta{}, err
	}
	var meta backup.ObjectMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return backup.ObjectMeta{}, fmt.Errorf("opendalnative: decode stat JSON: %w", err)
	}
	return meta, nil
}

// Close marks the store closed and releases the Rust handle immediately without
// blocking on stalled in-flight FFI calls (the Rust side holds per-call Arc<Operator>).
func (s *nativeStore) Close() error {
	if !s.closed.CompareAndSwap(false, true) {
		return nil
	}
	if h := s.handle.Swap(0); h != 0 {
		s.be.closeHandle(h)
	}
	return nil
}
