package sys

import "golang.org/x/sys/unix"

func swapBundle(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }
