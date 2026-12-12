// Package sysmem reports the machine's memory for the "not enough memory" mark on models.
package sysmem

import "golang.org/x/sys/unix"

// Total is the machine's RAM in bytes; 0 if the system does not tell.
func Total() uint64 {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0
	}
	return uint64(info.Totalram) * uint64(info.Unit)
}
