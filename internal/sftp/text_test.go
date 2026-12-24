package sftp

import (
	"bytes"
	"errors"
	pkgsftp "github.com/pkg/sftp"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestTextFileRejectsUnsafePayloadBeforeTruncation(t *testing.T) {
	srv := startTestSFTPServer(t, "text")
	ssh, client := srv.dialSFTP(t)
	defer ssh.Close()
	defer client.Close()
	file := filepath.Join(srv.rootDir, "draft")
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"binary", append(bytes.Repeat([]byte("a"), 65536), 0), ErrNotText},
		{"bad utf8", []byte{0xe4, 0xb8}, ErrNotText},
		{"oversize", bytes.Repeat([]byte("x"), 3<<20), ErrFileTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			if data, err := client.ReadTextFile(file, 0); !errors.Is(err, tc.want) || data != nil {
				t.Fatalf("read returned %d bytes, %v", len(data), err)
			}
			if err := client.WriteTextFile(file, tc.data); !errors.Is(err, tc.want) {
				t.Fatalf("write returned %v", err)
			}
			if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, tc.data) {
				t.Fatalf("lost original file, size=%d err=%v", len(got), err)
			}
		})
	}
	for _, data := range [][]byte{bytes.Repeat([]byte("界!"), 1<<19), []byte("a\r\nb\n"), nil} {
		if err := client.WriteTextFile(file, data); err != nil {
			t.Fatal(err)
		}
		if got, err := client.ReadTextFile(file, 0); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("round trip %d bytes: got %d, %v", len(data), len(got), err)
		}
	}
}

type fullDiskHandler struct{ pkgsftp.FileWriter }
type fullDiskFile struct{ io.WriterAt }

func (fullDiskFile) WriteAt([]byte, int64) (int, error) { return 0, syscall.ENOSPC }
func (h fullDiskHandler) Filewrite(r *pkgsftp.Request) (io.WriterAt, error) {
	f, err := h.FileWriter.Filewrite(r)
	if err != nil {
		return nil, err
	}
	if strings.Contains(r.Filepath, ".tamigo-edit-") {
		return fullDiskFile{f}, nil
	}
	return f, nil
}
func TestTextFileDiskFullKeepsOriginal(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	handlers.FilePut = fullDiskHandler{handlers.FilePut}
	a, b := net.Pipe()
	server := pkgsftp.NewRequestServer(a, handlers)
	defer server.Close()
	go server.Serve()
	raw, err := pkgsftp.NewClientPipe(b, b)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{raw: raw}
	defer c.Close()
	f, err := raw.OpenFile("/config", os.O_CREATE|os.O_WRONLY)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteTextFile("/config", []byte("after")); err == nil || !strings.Contains(err.Error(), "write text") {
		t.Fatalf("expected write failure: %v", err)
	}
	got, err := c.ReadTextFile("/config", 128)
	if err != nil || string(got) != "original" {
		t.Fatalf("lost original: %s %v", got, err)
	}
	files, err := raw.ReadDir("/")
	if err != nil || len(files) != 1 {
		t.Fatalf("stage left behind: %v %v", files, err)
	}
}

func TestEditSymlinkPreservesLinkAndRejectsRetarget(t *testing.T) {
	srv := startTestSFTPServer(t, "symlink")
	ssh, client := srv.dialSFTP(t)
	defer ssh.Close()
	defer client.Close()
	link := filepath.Join(srv.rootDir, "current")
	for _, name := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(srv.rootDir, name), []byte("start"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("first", link); err != nil {
		t.Skip(err)
	}
	target, err := client.TextTarget(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ReplaceTextTarget(link, target, []byte("done"), "start"); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != "first" {
		t.Fatal("replaced symlink")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "done" {
		t.Fatal("target not saved")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("second", link); err != nil {
		t.Fatal(err)
	}
	if err := client.ReplaceTextTarget(link, target, []byte("wrong"), "start"); err == nil {
		t.Fatal("saved to different target")
	}
	if data, err := os.ReadFile(link); err != nil || string(data) != "start" {
		t.Fatal("overwrote different file")
	}
}

func TestTextTargetChecksEachDirectoryBeforeDotDot(t *testing.T) {
	srv := startTestSFTPServer(t, "component")
	ssh, client := srv.dialSFTP(t)
	defer ssh.Close()
	defer client.Close()
	join := func(s string) string { return filepath.Join(srv.rootDir, s) }
	for _, version := range []string{"a", "b"} {
		if err := os.MkdirAll(join(version+"/sub"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(join(version+"/config"), []byte("same"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(join("config"), []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a/sub", join("current")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("current/../config", join("edit")); err != nil {
		t.Fatal(err)
	}
	link := join("edit")
	target, err := client.TextTarget(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.ReplaceTextTarget(link, target, []byte("updated"), "same"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(join("a/config")); err != nil || string(data) != "updated" {
		t.Fatal("resolved .. before following link")
	}
	if err := os.WriteFile(join("a/config"), []byte("same"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(join("current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b/sub", join("current")); err != nil {
		t.Fatal(err)
	}
	if err := client.ReplaceTextTarget(link, target, []byte("wrong"), "same"); err == nil {
		t.Fatal("accepted retargeted parent")
	}
	for _, name := range []string{"config", "a/config", "b/config"} {
		if data, err := os.ReadFile(join(name)); err != nil || string(data) != "same" {
			t.Fatal("changed", name)
		}
	}
}
