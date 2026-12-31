//go:build !darwin

package fixture

import "os"

// place puts a program somewhere else as well.
func place(from, to string) error { return os.Link(from, to) }
