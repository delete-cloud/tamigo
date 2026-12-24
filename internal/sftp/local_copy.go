package sftp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// includesLocal checks directory identity, including symlinked parents and
// alternative spellings on case-insensitive filesystems.
func includesLocal(ancestor os.FileInfo, dir string) (bool, error) {
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(p)
		if err != nil {
			return false, err
		}
		if os.SameFile(ancestor, info) {
			return true, nil
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false, nil
		}
		p = parent
	}
}

func execLocalCopy(ctx context.Context, req TransferRequest, tracker *progressTracker) error {
	src := filepath.Clean(req.Sources[0])
	name := filepath.Base(src)
	if err := ValidateEntryName(name); err != nil {
		return err
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		inside, err := includesLocal(info, req.Destination)
		if err != nil {
			return err
		}
		if inside {
			return fmt.Errorf("cannot copy a directory into itself")
		}
	}
	names, err := localNameMap(req.Destination)
	if err != nil {
		return err
	}
	dst := filepath.Join(req.Destination, name)
	prev, err := os.Lstat(dst)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if prev != nil {
		switch req.Collision {
		case CollisionSkip:
			return nil
		case CollisionKeepBoth:
			dst = filepath.Join(req.Destination, FreeName(name, info.IsDir(), names))
		case CollisionReplace:
			contains, err := includesLocal(prev, filepath.Dir(src))
			if err != nil {
				return err
			}
			if contains || os.SameFile(prev, info) {
				return fmt.Errorf("cannot replace the source or its parent")
			}
			if req.TrashLocal == nil {
				return fmt.Errorf("trash unavailable for local replacement")
			}
		default:
			return fmt.Errorf("unresolved local copy conflict")
		}
	}
	size, files, err := measureLocalPath(ctx, src)
	if err != nil {
		return err
	}
	tracker.setTotals(size, files)
	// Finish reading the source before trashing an existing destination. Keep
	// staging private and only clean up the directory that we created.
	stage, err := os.MkdirTemp(req.Destination, ".tamigo-copy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	ready := filepath.Join(stage, "item")
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ErrTransferCancelled
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(ready, rel)
		meta, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Mkdir(target, meta.Mode().Perm()|0700)
		}
		if meta.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if !meta.Mode().IsRegular() {
			return fmt.Errorf("cannot copy special file %q", p)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, meta.Mode().Perm())
		if err != nil {
			return err
		}
		tracker.startFile(d.Name())
		copyErr := copyWithProgress(ctx, out, in, tracker)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		tracker.finishFile()
		return nil
	})
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ErrTransferCancelled
	}
	if prev != nil && req.Collision == CollisionReplace {
		if err := req.TrashLocal(ctx, dst, prev); err != nil {
			return fmt.Errorf("move existing item to trash: %w", err)
		}
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return fmt.Errorf("destination %q no longer available", dst)
	}
	return publishLocalCopy(ready, dst)
}
