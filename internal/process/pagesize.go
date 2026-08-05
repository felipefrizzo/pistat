package process

import "golang.org/x/sys/unix"

func pageSize() int {
	if n := unix.Getpagesize(); n > 0 {
		return n
	}
	return 4096
}
