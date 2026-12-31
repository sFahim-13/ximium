package fixture

import "golang.org/x/sys/unix"

// place puts a program somewhere else as well. With a hard link macOS would
// name any of its places when it is asked where a running program lies.
func place(from, to string) error { return unix.Clonefile(from, to, 0) }
