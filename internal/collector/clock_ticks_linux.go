//go:build linux

package collector

import "golang.org/x/sys/unix"

func clockTicks() int64 {
	if hz, err := unix.Sysconf(unix.SC_CLK_TCK); err == nil && hz > 0 {
		return hz
	}
	return 100
}
