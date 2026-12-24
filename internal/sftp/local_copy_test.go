package sftp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func runCopyForTest(ctx context.Context, r TransferRequest) error {
	tracker := newProgressTracker(func(string, int64, int64, float64, float64, int, int) {})
	return execLocalCopy(ctx, r, tracker)
}
func TestLocalCopyFolderReplacementRequiresTrash(t *testing.T) {
	root, dst, bin := t.TempDir(), t.TempDir(), t.TempDir()
	src := filepath.Join(root, "docs")
	prev := filepath.Join(dst, "docs")
	for _, dir := range []string{src, prev} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "source"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prev, "before"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	r := TransferRequest{Direction: DirectionLocal, Sources: []string{src}, Destination: dst, Collision: CollisionReplace}
	refused := errors.New("trash unavailable")
	r.TrashLocal = func(context.Context, string, os.FileInfo) error { return refused }
	if err := runCopyForTest(t.Context(), r); !errors.Is(err, refused) {
		t.Fatalf("trash failure lost: %v", err)
	}
	files, err := os.ReadDir(dst)
	if err != nil || len(files) != 1 {
		t.Fatalf("staging leak: %v %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(prev, "before")); err != nil {
		t.Fatal(err)
	}
	r.TrashLocal = func(_ context.Context, name string, _ os.FileInfo) error {
		return os.Rename(name, filepath.Join(bin, "old"))
	}
	if err := runCopyForTest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(src, "source"), filepath.Join(prev, "source"), filepath.Join(bin, "old", "before")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	r.Collision = CollisionKeepBoth
	if err := runCopyForTest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "docs 2", "source")); err != nil {
		t.Fatal(err)
	}
}

func TestLocalCopyRejectsSelfAncestorsAndCancelledOperations(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "folder")
	child := filepath.Join(folder, "folder")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	r := TransferRequest{Direction: DirectionLocal, Collision: CollisionReplace, TrashLocal: func(context.Context, string, os.FileInfo) error { t.Fatal("unsafe trash"); return nil }}
	for _, pair := range [][2]string{{folder, root}, {folder, child}, {child, root}} {
		r.Sources = []string{pair[0]}
		r.Destination = pair[1]
		if err := runCopyForTest(t.Context(), r); err == nil {
			t.Fatalf("allowed %v", pair)
		}
	}
	alias := filepath.Join(root, "alias")
	if os.Symlink(child, alias) == nil {
		r.Sources = []string{folder}
		r.Destination = alias
		if err := runCopyForTest(t.Context(), r); err == nil {
			t.Fatalf("allowed alias into source")
		}
	}
	r.Sources = []string{folder}
	r.Destination = t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := runCopyForTest(ctx, r); !errors.Is(err, ErrTransferCancelled) {
		t.Fatalf("cancellation: %v", err)
	}
}
func TestPublishLocalCopyRefusesLateCollision(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publishLocalCopy(src, dst); err == nil {
		t.Fatal("overwrote existing target")
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "prior" {
		t.Fatalf("overwritten %s %v", data, err)
	}
}
