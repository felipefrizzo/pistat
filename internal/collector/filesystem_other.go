//go:build !linux

package collector

import (
	"fmt"
	"io/fs"
)

// NewFilesystem is Linux-only: capacity comes from Statfs on real mount points.
func NewFilesystem(fs.FS) (Collector, error) {
	return nil, fmt.Errorf("%w: filesystem requires linux", ErrUnsupported)
}
