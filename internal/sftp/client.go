package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	tssh "github.com/delete-cloud/tamigo/internal/ssh"
)

// DefaultMaxEditFileBytes is the default 2 MiB safety cap when loading a remote
// file into the text editor.
const DefaultMaxEditFileBytes int64 = 2 * 1024 * 1024

var (
	// ErrFileTooLarge is returned by ReadTextFile when a remote file exceeds maxBytes.
	ErrFileTooLarge = errors.New("sftp: file exceeds maximum allowed size")
	// ErrInvalidPath is returned when an empty or invalid path is passed.
	ErrInvalidPath = errors.New("sftp: invalid path")
	// ErrTransferCancelled is returned when a transfer job is cancelled.
	ErrTransferCancelled = errors.New("sftp: transfer cancelled")
	// ErrJobNotFound is returned when referencing an unknown TransferQueue job ID.
	ErrJobNotFound = errors.New("sftp: transfer job not found")
)

// FileEntry describes a remote filesystem entry returned by ListDir or Stat.
type FileEntry struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"`
	Size       int64       `json:"size"`
	Mode       fs.FileMode `json:"mode"`
	ModTime    time.Time   `json:"modTime"`
	IsDir      bool        `json:"isDir"`
	IsSymlink  bool        `json:"isSymlink"`
	LinkTarget string      `json:"linkTarget,omitempty"`
}

// Client wraps a github.com/pkg/sftp client with Tamio's file browser,
// remote editor, and transfer primitives.
type Client struct {
	raw         *pkgsftp.Client
	ownedCloser io.Closer

	closeOnce sync.Once
	closeErr  error
}

// NewClient opens an SFTP subsystem over a connected Tamio SSH client.
// Close() only closes the SFTP subsystem; the caller remains responsible for sshClient.Close().
func NewClient(sshClient *tssh.Client) (*Client, error) {
	if sshClient == nil || sshClient.RawClient() == nil {
		return nil, fmt.Errorf("sftp: ssh client must not be nil")
	}
	return NewClientFromSSH(sshClient.RawClient())
}

// NewClientOwned opens an SFTP subsystem over sshClient and takes ownership of
// sshClient so that Client.Close() closes both the SFTP subsystem and sshClient.
// If opening the SFTP subsystem fails, sshClient is closed before returning the error.
func NewClientOwned(sshClient *tssh.Client) (*Client, error) {
	return NewClientOwnedContext(context.Background(), sshClient)
}

// NewClientOwnedContext opens an SFTP subsystem over sshClient with context cancellation
// and takes ownership of sshClient. If ctx is cancelled while opening the subsystem
// (session open, subsystem request, or SFTP init/version handshake), sshClient is closed
// immediately to unblock initialization and a wrapped context error is returned.
func NewClientOwnedContext(ctx context.Context, sshClient *tssh.Client) (*Client, error) {
	if sshClient == nil || sshClient.RawClient() == nil {
		return nil, fmt.Errorf("sftp: ssh client must not be nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		_ = sshClient.Close()
		return nil, fmt.Errorf("sftp: open subsystem: %w", err)
	}

	initDone := make(chan struct{})
	var watcherDone chan struct{}
	if ctx.Done() != nil {
		watcherDone = make(chan struct{})
		go func() {
			defer close(watcherDone)
			select {
			case <-ctx.Done():
				_ = sshClient.Close()
			case <-initDone:
			}
		}()
	}

	sc, err := pkgsftp.NewClient(sshClient.RawClient())
	close(initDone)
	if watcherDone != nil {
		<-watcherDone
	}
	if err != nil {
		_ = sshClient.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("sftp: open subsystem: %w", ctxErr)
		}
		return nil, fmt.Errorf("sftp: open subsystem: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		_ = sshClient.Close()
		_ = sc.Close()
		return nil, fmt.Errorf("sftp: open subsystem: %w", ctxErr)
	}
	return &Client{raw: sc, ownedCloser: sshClient}, nil
}

// NewClientFromSSH opens an SFTP subsystem over a raw golang.org/x/crypto/ssh client.
func NewClientFromSSH(raw *ssh.Client) (*Client, error) {
	if raw == nil {
		return nil, fmt.Errorf("sftp: raw ssh client must not be nil")
	}
	sc, err := pkgsftp.NewClient(raw)
	if err != nil {
		return nil, fmt.Errorf("sftp: open subsystem: %w", err)
	}
	return &Client{raw: sc}, nil
}

// Raw exposes the underlying *pkgsftp.Client for advanced operations.
func (c *Client) Raw() *pkgsftp.Client {
	return c.raw
}

// Close closes the underlying owned SSH connection (if constructed via NewClientOwned /
// NewClientOwnedContext) and the SFTP subsystem channel. Closing the owned SSH transport
// first immediately unblocks pkg/sftp's receiver loop on dead or hung connections.
// Safe to call multiple times.
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		var errs []error
		if c.ownedCloser != nil {
			if err := c.ownedCloser.Close(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				errs = append(errs, err)
			}
		}
		if c.raw != nil {
			if err := c.raw.Close(); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				if c.ownedCloser == nil {
					errs = append(errs, err)
				}
			}
		}
		c.closeErr = errors.Join(errs...)
	})
	return c.closeErr
}

// WorkingDir returns the remote session's initial working directory.
func (c *Client) WorkingDir() (string, error) {
	if c == nil || c.raw == nil {
		return "", fmt.Errorf("sftp: client is closed")
	}
	wd, err := c.raw.Getwd()
	if err != nil {
		return "", fmt.Errorf("sftp: getwd: %w", err)
	}
	return wd, nil
}

// ListDir returns the entries in remotePath sorted with directories first,
// then case-insensitive name order.
func (c *Client) ListDir(remotePath string) ([]FileEntry, error) {
	if strings.TrimSpace(remotePath) == "" {
		return nil, fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	infos, err := c.raw.ReadDir(remotePath)
	if err != nil {
		return nil, fmt.Errorf("sftp: list %q: %w", remotePath, err)
	}
	entries := make([]FileEntry, 0, len(infos))
	for _, info := range infos {
		name := info.Name()
		if name == "." || name == ".." {
			continue
		}
		fullPath := path.Join(remotePath, name)
		entries = append(entries, c.fileInfoToEntry(fullPath, info))
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		li, lj := strings.ToLower(entries[i].Name), strings.ToLower(entries[j].Name)
		if li != lj {
			return li < lj
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// Stat returns metadata for remotePath.
func (c *Client) Stat(remotePath string) (FileEntry, error) {
	if strings.TrimSpace(remotePath) == "" {
		return FileEntry{}, fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	info, err := c.raw.Lstat(remotePath)
	if err != nil {
		return FileEntry{}, fmt.Errorf("sftp: stat %q: %w", remotePath, err)
	}
	return c.fileInfoToEntry(remotePath, info), nil
}

func (c *Client) fileInfoToEntry(fullPath string, info fs.FileInfo) FileEntry {
	isSymlink := info.Mode()&fs.ModeSymlink != 0
	isDir := info.IsDir()
	var linkTarget string
	if isSymlink {
		if target, err := c.raw.ReadLink(fullPath); err == nil {
			linkTarget = target
		}
		if resolved, err := c.raw.Stat(fullPath); err == nil {
			isDir = resolved.IsDir()
		}
	}
	return FileEntry{
		Name:       info.Name(),
		Path:       fullPath,
		Size:       info.Size(),
		Mode:       info.Mode(),
		ModTime:    info.ModTime().UTC(),
		IsDir:      isDir,
		IsSymlink:  isSymlink,
		LinkTarget: linkTarget,
	}
}

// Mkdir creates remotePath and any missing parent directories.
func (c *Client) Mkdir(remotePath string) error {
	if strings.TrimSpace(remotePath) == "" {
		return fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	if err := c.raw.MkdirAll(remotePath); err != nil {
		return fmt.Errorf("sftp: mkdir %q: %w", remotePath, err)
	}
	return nil
}

// Remove deletes a remote file, symlink, or directory (recursively).
func (c *Client) Remove(remotePath string) error {
	if strings.TrimSpace(remotePath) == "" || strings.ContainsRune(remotePath, 0) {
		return fmt.Errorf("%w: refusing to remove %q", ErrInvalidPath, remotePath)
	}
	for _, seg := range strings.Split(remotePath, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: refusing to remove traversal path %q", ErrInvalidPath, remotePath)
		}
	}
	cleaned := path.Clean(remotePath)
	if cleaned == "/" || cleaned == "." || cleaned == ".." {
		return fmt.Errorf("%w: refusing to remove %q", ErrInvalidPath, remotePath)
	}
	info, err := c.raw.Lstat(remotePath)
	if err != nil {
		return fmt.Errorf("sftp: stat before remove %q: %w", remotePath, err)
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		if err := c.raw.Remove(remotePath); err != nil {
			return fmt.Errorf("sftp: remove %q: %w", remotePath, err)
		}
		return nil
	}
	return c.removeDirRecursive(remotePath)
}

func (c *Client) removeDirRecursive(dir string) error {
	children, err := c.raw.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("sftp: read dir %q: %w", dir, err)
	}
	for _, child := range children {
		name := child.Name()
		if name == "." || name == ".." {
			continue
		}
		childPath := path.Join(dir, name)
		if child.IsDir() && child.Mode()&fs.ModeSymlink == 0 {
			if err := c.removeDirRecursive(childPath); err != nil {
				return err
			}
		} else {
			if err := c.raw.Remove(childPath); err != nil {
				return fmt.Errorf("sftp: remove %q: %w", childPath, err)
			}
		}
	}
	if err := c.raw.RemoveDirectory(dir); err != nil {
		return fmt.Errorf("sftp: rmdir %q: %w", dir, err)
	}
	return nil
}

// Rename moves or renames a remote file or directory.
func (c *Client) Rename(oldPath, newPath string) error {
	if strings.TrimSpace(oldPath) == "" || strings.TrimSpace(newPath) == "" {
		return fmt.Errorf("%w: oldPath and newPath must not be empty", ErrInvalidPath)
	}
	if err := c.raw.PosixRename(oldPath, newPath); err != nil {
		// Fall back to standard SFTP Rename if server does not advertise posix-rename@openssh.com.
		if err2 := c.raw.Rename(oldPath, newPath); err2 != nil {
			return fmt.Errorf("sftp: rename %q -> %q: %w", oldPath, newPath, err2)
		}
	}
	return nil
}

// ReadTextFile reads a remote file for editing, failing fast with ErrFileTooLarge
// if the file exceeds maxBytes (defaults to DefaultMaxEditFileBytes when <= 0).
func (c *Client) ReadTextFile(remotePath string, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(remotePath) == "" {
		return nil, fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxEditFileBytes
	}

	info, err := c.raw.Stat(remotePath)
	if err != nil {
		return nil, fmt.Errorf("sftp: stat %q: %w", remotePath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrNotText, remotePath)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %q is %d bytes (limit %d)", ErrFileTooLarge, remotePath, info.Size(), maxBytes)
	}

	f, err := c.raw.Open(remotePath)
	if err != nil {
		return nil, fmt.Errorf("sftp: open %q: %w", remotePath, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("sftp: read %q: %w", remotePath, err)
	}
	if err := ValidateTextFile(data, maxBytes); err != nil {
		return nil, fmt.Errorf("sftp: read %q: %w", remotePath, err)
	}
	if int64(len(data)) != info.Size() {
		return nil, fmt.Errorf("sftp: size changed while reading %q: %w", remotePath, io.ErrUnexpectedEOF)
	}
	return data, nil
}

// TextTarget resolves each path component before handling its successor.
// Some SFTP servers clean RealPath lexically: "link/.." may mean a different
// directory after link expansion. Never clean the unresolved suffix.
func (c *Client) TextTarget(name string) (string, error) {
	if !path.IsAbs(name) {
		cwd, err := c.raw.RealPath(".")
		if err != nil {
			return "", err
		}
		if !path.IsAbs(cwd) {
			return "", ErrInvalidPath
		}
		name = cwd + "/" + name
	}
	resolved := "/"
	hops := 0
	for n := 0; name != ""; n++ {
		if n >= 1024 || len(name) > 65536 {
			return "", ErrInvalidPath
		}
		part, rest, more := strings.Cut(name, "/")
		name = rest
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = path.Dir(resolved)
			continue
		}
		candidate := path.Join(resolved, part)
		info, err := c.raw.Lstat(candidate)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			hops++
			if hops > 40 {
				return "", fmt.Errorf("%w: too many symbolic links", ErrInvalidPath)
			}
			dest, err := c.raw.ReadLink(candidate)
			if err != nil {
				return "", err
			}
			if dest == "" || strings.ContainsRune(dest, 0) {
				return "", ErrInvalidPath
			}
			if path.IsAbs(dest) {
				resolved = "/"
			}
			if more {
				dest += "/" + rest
			}
			name = dest
			continue
		}
		if !more {
			if !info.Mode().IsRegular() {
				return "", ErrNotText
			}
			return candidate, nil
		}
		if !info.IsDir() {
			return "", ErrInvalidPath
		}
		resolved = candidate
	}
	return "", ErrNotText
}

// WriteTextFile never opens the original for truncation. Stage a private
// sibling and publish it only after all data and metadata writes succeed.
func (c *Client) WriteTextFile(remotePath string, data []byte) error {
	return c.writeText(remotePath, data, nil, "")
}

// ReplaceTextFile compares the current text when no earlier path binding
// is available. Editors retain the target from load and use ReplaceTextTarget.
func (c *Client) ReplaceTextFile(remotePath string, data []byte, expected string) error {
	return c.writeText(remotePath, data, &expected, "")
}

// ReplaceTextTarget checks the link target and original text before publication.
// SFTP offers an atomic rename but no atomic content compare-and-swap.
func (c *Client) ReplaceTextTarget(remotePath, target string, data []byte, expected string) error {
	return c.writeText(remotePath, data, &expected, target)
}

func (c *Client) writeText(remotePath string, data []byte, expected *string, target string) error {
	if strings.TrimSpace(remotePath) == "" {
		return fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	if err := ValidateTextFile(data, DefaultMaxEditFileBytes); err != nil {
		return err
	}
	link := remotePath
	old, err := c.raw.Lstat(remotePath)
	if err == nil {
		remotePath, err = c.TextTarget(link)
		if err != nil {
			return err
		}
		old, err = c.raw.Lstat(remotePath)
		if err != nil {
			return err
		}
	}
	if target != "" && target != remotePath {
		return errors.New("sftp: link changed before save")
	}
	if err != nil && (!os.IsNotExist(err) || expected != nil) {
		return err
	}
	if old != nil && !old.Mode().IsRegular() {
		return fmt.Errorf("%w: not a regular file", ErrInvalidPath)
	}
	tmp := path.Join(path.Dir(remotePath), ".tamigo-edit-"+uuid.NewString())
	f, err := c.raw.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return fmt.Errorf("sftp: stage text: %w", err)
	}
	defer func() {
		if tmp != "" {
			_ = c.raw.Remove(tmp)
		}
	}()
	if err = c.raw.Chmod(tmp, 0600); err == nil {
		var n int
		n, err = f.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	closeErr := f.Close()
	if err != nil {
		return fmt.Errorf("sftp: write text: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("sftp: close text: %w", closeErr)
	}
	if old == nil {
		err = c.raw.Rename(tmp, remotePath)
	} else {
		// Avoid silently transferring ownership of a file edited by another user.
		staged, statErr := c.raw.Lstat(tmp)
		if statErr != nil {
			return statErr
		}
		a, ok := old.Sys().(*pkgsftp.FileStat)
		b, has := staged.Sys().(*pkgsftp.FileStat)
		if ok && has && (a.UID != b.UID || a.GID != b.GID) {
			if err := c.raw.Chown(tmp, int(a.UID), int(a.GID)); err != nil {
				return err
			}
		}
		if err := c.raw.Chmod(tmp, old.Mode().Perm()); err != nil {
			return err
		}
		if expected != nil {
			current, err := c.ReadTextFile(remotePath, DefaultMaxEditFileBytes)
			if err != nil {
				return err
			}
			if string(current) != *expected {
				return errors.New("sftp: original changed before save")
			}
		}
		latest, err := c.raw.Lstat(remotePath)
		if err != nil {
			return err
		}
		if latest.Mode() != old.Mode() || latest.Size() != old.Size() || !latest.ModTime().Equal(old.ModTime()) {
			return errors.New("sftp: original changed before save")
		}
		if resolved, err := c.TextTarget(link); err != nil || resolved != remotePath {
			return errors.New("sftp: link changed before save")
		}
		// Never fall back to deleting or moving the original out of the way.
		err = c.raw.PosixRename(tmp, remotePath)
	}
	if err != nil {
		return fmt.Errorf("sftp: publish text: %w", err)
	}
	tmp = ""
	return nil
}

// MoveNoReplace uses ordinary SFTP rename. PosixRename would overwrite the
// target if another client created it between the listing and the drop.
func (c *Client) MoveNoReplace(src, dst string) error {
	return c.raw.Rename(src, dst)
}
