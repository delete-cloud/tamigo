package sftp

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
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
	raw *pkgsftp.Client
}

// NewClient opens an SFTP subsystem over a connected Tamio SSH client.
func NewClient(sshClient *tssh.Client) (*Client, error) {
	if sshClient == nil || sshClient.RawClient() == nil {
		return nil, fmt.Errorf("sftp: ssh client must not be nil")
	}
	return NewClientFromSSH(sshClient.RawClient())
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

// Close closes the SFTP subsystem channel.
func (c *Client) Close() error {
	if c == nil || c.raw == nil {
		return nil
	}
	return c.raw.Close()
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
	if strings.TrimSpace(remotePath) == "" || path.Clean(remotePath) == "/" {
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
	if info.IsDir() {
		return nil, fmt.Errorf("sftp: %q is a directory", remotePath)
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
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %q exceeded limit %d bytes while reading", ErrFileTooLarge, remotePath, maxBytes)
	}
	return data, nil
}

// WriteTextFile writes data to remotePath (creating or truncating it).
func (c *Client) WriteTextFile(remotePath string, data []byte) error {
	if strings.TrimSpace(remotePath) == "" {
		return fmt.Errorf("%w: remotePath must not be empty", ErrInvalidPath)
	}
	f, err := c.raw.Create(remotePath)
	if err != nil {
		return fmt.Errorf("sftp: create %q: %w", remotePath, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("sftp: write %q: %w", remotePath, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("sftp: close %q: %w", remotePath, err)
	}
	return nil
}
