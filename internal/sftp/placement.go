package sftp

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// CollisionPolicy controls how TransferQueue resolves name collisions at the destination.
type CollisionPolicy string

const (
	// CollisionAsk prompts the user per colliding destination item (UI-resolved before enqueueing).
	CollisionAsk CollisionPolicy = "ask"
	// CollisionReplace overwrites existing files and merges existing directories.
	// When replacing a file with a directory (or vice versa), the destination entry is removed first.
	CollisionReplace CollisionPolicy = "replace"
	// CollisionMerge combines directories without authorizing replacement
	// of nested files. Any remaining name conflicts keep both copies.
	CollisionMerge CollisionPolicy = "merge"
	// CollisionKeepBoth picks an unused Finder-style name ("notes 2.txt", "notes 3.txt").
	CollisionKeepBoth CollisionPolicy = "keepBoth"
	// CollisionSkip skips any source item whose name already exists at the destination.
	CollisionSkip CollisionPolicy = "skip"
)

// Validate checks that CollisionPolicy is a known value.
func (p CollisionPolicy) Validate() error {
	switch p {
	case CollisionReplace, CollisionKeepBoth, CollisionSkip, CollisionMerge:
		return nil
	default:
		return fmt.Errorf("sftp: invalid collision policy %q", p)
	}
}

// FreeName generates an unused destination name matching Tamio's Finder-style naming:
// "notes.txt" -> "notes 2.txt", "notes 3.txt"; folders keep dots intact ("v1.0" -> "v1.0 2").
func FreeName(name string, isDir bool, taken map[string]bool) string {
	var ext, stem string
	if !isDir {
		dot := strings.LastIndexByte(name, '.')
		// Treat leading-dot hidden files without a second dot (".bashrc") as having no extension.
		if dot > 0 && dot < len(name)-1 {
			stem = name[:dot]
			ext = name[dot+1:]
		} else {
			stem = name
		}
	} else {
		stem = name
	}

	for n := 2; ; n++ {
		var candidate string
		if ext == "" {
			candidate = fmt.Sprintf("%s %d", stem, n)
		} else {
			candidate = fmt.Sprintf("%s %d.%s", stem, n, ext)
		}
		if _, exists := taken[candidate]; !exists {
			return candidate
		}
	}
}

// ValidateEntryName validates that name is a single, safe filename component
// without path separators, traversal segments, NUL bytes, or Windows drive prefixes.
func ValidateEntryName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("%w: unsafe entry name %q", ErrInvalidPath, name)
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return fmt.Errorf("%w: entry name %q contains illegal separator or NUL", ErrInvalidPath, name)
	}
	if len(name) >= 2 && name[1] == ':' && ((name[0] >= 'a' && name[0] <= 'z') || (name[0] >= 'A' && name[0] <= 'Z')) {
		return fmt.Errorf("%w: entry name %q contains drive prefix", ErrInvalidPath, name)
	}
	if filepath.VolumeName(name) != "" {
		return fmt.Errorf("%w: entry name %q contains volume prefix", ErrInvalidPath, name)
	}
	return nil
}

// EnsureContainedLocalPath verifies that target resolves strictly inside baseDir.
func EnsureContainedLocalPath(baseDir, target string) error {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return fmt.Errorf("%w: resolve base dir %q: %w", ErrInvalidPath, baseDir, err)
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("%w: resolve target %q: %w", ErrInvalidPath, target, err)
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return fmt.Errorf("%w: relative path %q -> %q: %w", ErrInvalidPath, absBase, absTarget, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: target %q escapes destination %q", ErrInvalidPath, target, baseDir)
	}
	return nil
}

// ResolvePlacement determines the target name for an incoming item given existing
// entries (name -> isDir) in the destination folder and updates existing in place.
func ResolvePlacement(name string, isDir bool, existing map[string]bool, policy CollisionPolicy) (resolvedName string, needsClear bool, skip bool) {
	base := path.Base(name)
	existingIsDir, exists := existing[base]
	if !exists {
		existing[base] = isDir
		return base, false, false
	}

	switch policy {
	case CollisionSkip:
		return "", false, true
	case CollisionReplace:
		existing[base] = isDir
		return base, existingIsDir != isDir, false
	case CollisionMerge:
		if isDir && existingIsDir {
			return base, false, false
		}
		fallthrough
	case CollisionKeepBoth:
		free := FreeName(base, isDir, existing)
		existing[free] = isDir
		return free, false, false
	default:
		// Unreachable for validated policies.
		return "", false, true
	}
}

// resolveDestination also checks the actual filesystem. An exact directory
// listing cannot tell whether README aliases readme, or whether the next free
// suffix already exists in another spelling. Never infer this from case
// folding alone: case-sensitive volumes must keep distinct names intact.
func resolveDestination(remote *Client, dir, name string, isDir bool, existing map[string]bool, policy CollisionPolicy) (string, bool, bool, error) {
	for {
		candidate, clear, skip := ResolvePlacement(name, isDir, existing, policy)
		if skip || policy == CollisionReplace {
			return candidate, clear, skip, nil
		}
		if err := ValidateEntryName(candidate); err != nil {
			return "", false, false, err
		}
		var info os.FileInfo
		var err error
		if remote == nil {
			info, err = os.Lstat(filepath.Join(dir, candidate))
		} else {
			info, err = remote.raw.Lstat(path.Join(dir, candidate))
		}
		if os.IsNotExist(err) {
			return candidate, false, false, nil
		}
		if err != nil {
			return "", false, false, fmt.Errorf("sftp: check destination %q: %w", candidate, err)
		}
		if policy == CollisionMerge && candidate == name && isDir && info.IsDir() {
			return candidate, false, false, nil
		}
		existing[candidate] = info.IsDir()
	}
}
