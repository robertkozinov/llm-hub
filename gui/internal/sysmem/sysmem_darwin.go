// Package sysmem reports the machine's memory for the "not enough memory" mark on models.
package sysmem

import "golang.org/x/sys/unix"

// Total is the Mac's unified memory in bytes; 0 if the system does not tell.
func Total() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
}
