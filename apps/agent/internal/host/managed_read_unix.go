//go:build unix

package host

import "golang.org/x/sys/unix"

// A FIFO substituted between Lstat and Open must not strand a worker.
const managedOpenFlags = unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW
