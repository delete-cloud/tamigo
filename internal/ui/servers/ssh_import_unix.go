//go:build unix && !android && !ios

package servers

import "syscall"

// A path swapped for a FIFO between stat and open must never stall the UI.
const sshImportOpenFlags = syscall.O_NONBLOCK
