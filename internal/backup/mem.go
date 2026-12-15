package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

type memObject struct {
	data         []byte
	etag         string
	lastModified time.Time
}

// MemStore is a thread-safe in-memory ObjectStore for tests and local sandboxing.
// Optional FaultHook can inject errors for specific (op, path) invocations.
type MemStore struct {
	mu        sync.RWMutex
	objects   map[string]memObject
	closed    bool
	now       func() time.Time
	FaultHook func(ctx context.Context, op, objectPath string) error
}

// NewMemStore creates an empty MemStore.
func NewMemStore() *MemStore {
	return &MemStore{
		objects: make(map[string]memObject),
		now:     time.Now,
	}
}

// SetClock overrides the clock used for ObjectMeta.LastModified (useful in tests).
func (m *MemStore) SetClock(fn func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fn == nil {
		m.now = time.Now
		return
	}
	m.now = fn
}

func (m *MemStore) checkOp(ctx context.Context, op, objectPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	closed := m.closed
	hook := m.FaultHook
	m.mu.RUnlock()
	if closed {
		return ErrClosed
	}
	if hook != nil {
		return hook(ctx, op, objectPath)
	}
	return nil
}

// Check verifies the store is open and responsive.
func (m *MemStore) Check(ctx context.Context) error {
	return m.checkOp(ctx, "check", "")
}

// Read returns a defensive copy of the object at objectPath or ErrNotFound.
func (m *MemStore) Read(ctx context.Context, objectPath string) ([]byte, error) {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return nil, err
	}
	if err := m.checkOp(ctx, "read", norm); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil, ErrClosed
	}
	obj, ok := m.objects[norm]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, norm)
	}
	return append([]byte(nil), obj.data...), nil
}

// Write stores a defensive copy of data at objectPath.
func (m *MemStore) Write(ctx context.Context, objectPath string, data []byte) error {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	if err := m.checkOp(ctx, "write", norm); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.objects[norm] = memObject{
		data:         append([]byte(nil), data...),
		etag:         hex.EncodeToString(sum[:]),
		lastModified: m.now().UTC(),
	}
	return nil
}

// WriteIfNotExists atomically writes data at objectPath only if it does not
// already exist, returning ErrConflict otherwise.
func (m *MemStore) WriteIfNotExists(ctx context.Context, objectPath string, data []byte) error {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	if err := m.checkOp(ctx, "write_if_not_exists", norm); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	if _, exists := m.objects[norm]; exists {
		return fmt.Errorf("%w: %s", ErrConflict, norm)
	}
	m.objects[norm] = memObject{
		data:         append([]byte(nil), data...),
		etag:         hex.EncodeToString(sum[:]),
		lastModified: m.now().UTC(),
	}
	return nil
}

// Delete removes objectPath if present (idempotent, matching OpenDAL semantics).
func (m *MemStore) Delete(ctx context.Context, objectPath string) error {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return err
	}
	if err := m.checkOp(ctx, "delete", norm); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	delete(m.objects, norm)
	return nil
}

// List returns sorted ObjectMeta entries matching prefix ("" lists all objects).
func (m *MemStore) List(ctx context.Context, prefix string) ([]ObjectMeta, error) {
	normPrefix, err := normalizeListPrefix(prefix)
	if err != nil {
		return nil, err
	}
	if err := m.checkOp(ctx, "list", normPrefix); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil, ErrClosed
	}
	var out []ObjectMeta
	for k, obj := range m.objects {
		if normPrefix != "" && !strings.HasPrefix(k, normPrefix) {
			continue
		}
		out = append(out, ObjectMeta{
			Path:         k,
			Size:         int64(len(obj.data)),
			ETag:         obj.etag,
			LastModified: obj.lastModified,
		})
	}
	slices.SortFunc(out, func(a, b ObjectMeta) int {
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

// Stat returns ObjectMeta for objectPath or ErrNotFound.
func (m *MemStore) Stat(ctx context.Context, objectPath string) (ObjectMeta, error) {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return ObjectMeta{}, err
	}
	if err := m.checkOp(ctx, "stat", norm); err != nil {
		return ObjectMeta{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return ObjectMeta{}, ErrClosed
	}
	obj, ok := m.objects[norm]
	if !ok {
		return ObjectMeta{}, fmt.Errorf("%w: %s", ErrNotFound, norm)
	}
	return ObjectMeta{
		Path:         norm,
		Size:         int64(len(obj.data)),
		ETag:         obj.etag,
		LastModified: obj.lastModified,
	}, nil
}

// Close marks MemStore closed; subsequent operations return ErrClosed.
func (m *MemStore) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
}

// normalizeListPrefix validates a listing prefix, permitting "" (root) and
// preserving a trailing "/" directory boundary when supplied.
func normalizeListPrefix(prefix string) (string, error) {
	if prefix == "" {
		return "", nil
	}
	trailingSlash := strings.HasSuffix(prefix, "/")
	trimmed := strings.TrimSuffix(prefix, "/")
	if trimmed == "" {
		return "", fmt.Errorf("%w: absolute prefix %q is not allowed", ErrInvalidPath, prefix)
	}
	norm, err := NormalizeObjectPath(trimmed)
	if err != nil {
		return "", err
	}
	if trailingSlash {
		return norm + "/", nil
	}
	return norm, nil
}
