package scan

import "golang.org/x/sys/unix"

// onlineOnly reports files that exist only in iCloud or similar. Opening one
// would download it.
func onlineOnly(p string) bool {
	const dataless = 0x40000000
	var st unix.Stat_t
	return unix.Stat(p, &st) == nil && st.Flags&dataless != 0
}
