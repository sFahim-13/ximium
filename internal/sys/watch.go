package sys

// Target is a folder or registry key to watch.
type Target struct {
	ID   string // reported when something changes
	Dir  string
	Tree bool // include everything below
	Hive string
	Key  string
	View int
}
