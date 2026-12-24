package sftp

import "golang.org/x/sys/unix"

func publishLocalCopy(src, dst string) error { return unix.RenamexNp(src, dst, unix.RENAME_EXCL) }
