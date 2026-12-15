package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const tempFilePrefix = ".tamio-tmp-"

// LocalFSStore is a pure-Go ObjectStore backed by a local filesystem directory
// (including mounted NAS shares, Syncthing folders, and iCloud Drive containers).
// All writes are atomic (temp file + fsync + rename) and strictly jailed inside root.
type LocalFSStore struct {
	mu     sync.RWMutex
	root   string
	closed bool
}

// NewLocalFSStore opens or creates a LocalFSStore rooted at rootDir.
func NewLocalFSStore(rootDir string) (*LocalFSStore, error) {
	if strings.TrimSpace(rootDir) == "" {
		return nil, fmt.Errorf("%w: local filesystem root directory must not be empty", ErrInvalidConfig)
	}
	abs, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("%w: resolve root %q: %w", ErrInvalidConfig, rootDir, err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("backup: create root %q: %w", abs, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("backup: eval symlinks for root %q: %w", abs, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("backup: stat root %q: %w", resolved, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: root %q is not a directory", ErrInvalidConfig, resolved)
	}
	return &LocalFSStore{root: resolved}, nil
}

// Root returns the resolved absolute root directory of this store.
func (s *LocalFSStore) Root() string {
	return s.root
}

func (s *LocalFSStore) resolveJailedPath(objectPath string) (string, string, error) {
	norm, err := NormalizeObjectPath(objectPath)
	if err != nil {
		return "", "", err
	}
	full := filepath.Join(s.root, filepath.FromSlash(norm))
	if !isWithinRoot(s.root, full) {
		return "", "", fmt.Errorf("%w: %q escapes root", ErrInvalidPath, objectPath)
	}
	// Verify no existing ancestor or target symlink escapes the root jail.
	if err := verifyNoSymlinkEscape(s.root, full); err != nil {
		return "", "", err
	}
	return norm, full, nil
}

func isWithinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func verifyNoSymlinkEscape(root, target string) error {
	// Walk upward from target until we hit an existing path, then resolve symlinks
	// and verify the real target stays inside root.
	cur := target
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			realPath, evalErr := filepath.EvalSymlinks(cur)
			if evalErr != nil {
				return fmt.Errorf("%w: resolve symlink %q: %w", ErrInvalidPath, cur, evalErr)
			}
			if !isWithinRoot(root, realPath) {
				return fmt.Errorf("%w: symlink %q escapes root jail", ErrInvalidPath, cur)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("%w: path %q outside root", ErrInvalidPath, target)
		}
		cur = parent
	}
}

func (s *LocalFSStore) checkOpen(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return ErrClosed
	}
	return nil
}

// Check verifies the root directory exists and is writable.
func (s *LocalFSStore) Check(ctx context.Context) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	info, err := os.Stat(s.root)
	if err != nil {
		return fmt.Errorf("backup: check root %q: %w", s.root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %q is not a directory", ErrInvalidConfig, s.root)
	}
	// Verify write permissions with a transient probe file.
	tmp, err := os.CreateTemp(s.root, tempFilePrefix+"check-*")
	if err != nil {
		return fmt.Errorf("backup: root %q is not writable: %w", s.root, err)
	}
	name := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(name)
	return nil
}

// Read reads the entire object at objectPath, returning ErrNotFound if missing.
func (s *LocalFSStore) Read(ctx context.Context, objectPath string) ([]byte, error) {
	if err := s.checkOpen(ctx); err != nil {
		return nil, err
	}
	norm, full, err := s.resolveJailedPath(objectPath)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, norm)
		}
		return nil, fmt.Errorf("backup: read %s: %w", norm, err)
	}
	return data, nil
}

// Write atomically writes data to objectPath using temp-file + fsync + rename.
func (s *LocalFSStore) Write(ctx context.Context, objectPath string, data []byte) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	norm, full, err := s.resolveJailedPath(objectPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("backup: mkdir %s: %w", norm, err)
	}
	// Re-check symlink containment after MkdirAll.
	if err := verifyNoSymlinkEscape(s.root, dir); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, tempFilePrefix+"*")
	if err != nil {
		return fmt.Errorf("backup: create temp for %s: %w", norm, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("backup: chmod temp for %s: %w", norm, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("backup: write temp for %s: %w", norm, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("backup: sync temp for %s: %w", norm, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("backup: close temp for %s: %w", norm, err)
	}
	if err := os.Rename(tmpName, full); err != nil {
		return fmt.Errorf("backup: rename %s: %w", norm, err)
	}
	cleanup = false
	return nil
}

// WriteIfNotExists atomically creates objectPath using O_CREATE|O_EXCL|O_WRONLY
// so concurrent creators never overwrite an existing file. Returns ErrConflict
// if objectPath already exists.
func (s *LocalFSStore) WriteIfNotExists(ctx context.Context, objectPath string, data []byte) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	norm, full, err := s.resolveJailedPath(objectPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("backup: mkdir %s: %w", norm, err)
	}
	if err := verifyNoSymlinkEscape(s.root, dir); err != nil {
		return err
	}

	f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s", ErrConflict, norm)
		}
		return fmt.Errorf("backup: create exclusive %s: %w", norm, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(full)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("backup: write exclusive %s: %w", norm, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("backup: sync exclusive %s: %w", norm, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("backup: close exclusive %s: %w", norm, err)
	}
	cleanup = false
	return nil
}

// Delete removes objectPath if it exists (idempotent, matching OpenDAL semantics).
func (s *LocalFSStore) Delete(ctx context.Context, objectPath string) error {
	if err := s.checkOpen(ctx); err != nil {
		return err
	}
	norm, full, err := s.resolveJailedPath(objectPath)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("backup: delete %s: %w", norm, err)
	}
	return nil
}

// List walks objects under prefix and returns sorted non-directory ObjectMeta entries.
func (s *LocalFSStore) List(ctx context.Context, prefix string) ([]ObjectMeta, error) {
	if err := s.checkOpen(ctx); err != nil {
		return nil, err
	}
	normPrefix, err := normalizeListPrefix(prefix)
	if err != nil {
		return nil, err
	}

	walkRoot := s.root
	if normPrefix != "" {
		prefixDir := strings.TrimSuffix(normPrefix, "/")
		if !strings.HasSuffix(normPrefix, "/") {
			if idx := strings.LastIndexByte(prefixDir, '/'); idx >= 0 {
				prefixDir = prefixDir[:idx]
			} else {
				prefixDir = ""
			}
		}
		if prefixDir != "" {
			candidate := filepath.Join(s.root, filepath.FromSlash(prefixDir))
			if !isWithinRoot(s.root, candidate) {
				return nil, fmt.Errorf("%w: prefix %q escapes root", ErrInvalidPath, prefix)
			}
			if err := verifyNoSymlinkEscape(s.root, candidate); err != nil {
				return nil, err
			}
			info, statErr := os.Lstat(candidate)
			if statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					return nil, nil
				}
				return nil, fmt.Errorf("backup: list %q: %w", prefix, statErr)
			}
			if info.IsDir() {
				walkRoot = candidate
			}
		}
	}

	var out []ObjectMeta
	walkErr := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if p == s.root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, tempFilePrefix) {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			// Skip symlinks pointing outside root; fail if someone attempts traversal via prefix.
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if normPrefix != "" && !strings.HasPrefix(key, normPrefix) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		out = append(out, ObjectMeta{
			Path:         key,
			Size:         info.Size(),
			LastModified: info.ModTime().UTC(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("backup: list %q: %w", prefix, walkErr)
	}
	slices.SortFunc(out, func(a, b ObjectMeta) int {
		return strings.Compare(a.Path, b.Path)
	})
	return out, nil
}

// Stat returns metadata for objectPath or ErrNotFound.
func (s *LocalFSStore) Stat(ctx context.Context, objectPath string) (ObjectMeta, error) {
	if err := s.checkOpen(ctx); err != nil {
		return ObjectMeta{}, err
	}
	norm, full, err := s.resolveJailedPath(objectPath)
	if err != nil {
		return ObjectMeta{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectMeta{}, fmt.Errorf("%w: %s", ErrNotFound, norm)
		}
		return ObjectMeta{}, fmt.Errorf("backup: stat %s: %w", norm, err)
	}
	etag := ""
	if !info.IsDir() {
		f, openErr := os.Open(full)
		if openErr != nil {
			return ObjectMeta{}, fmt.Errorf("backup: stat hash %s: %w", norm, openErr)
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, f)
		_ = f.Close()
		if copyErr != nil {
			return ObjectMeta{}, fmt.Errorf("backup: stat hash %s: %w", norm, copyErr)
		}
		etag = hex.EncodeToString(h.Sum(nil))
	}
	return ObjectMeta{
		Path:         norm,
		Size:         info.Size(),
		ETag:         etag,
		LastModified: info.ModTime().UTC(),
		IsDir:        info.IsDir(),
	}, nil
}

// Close marks LocalFSStore closed.
func (s *LocalFSStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}
