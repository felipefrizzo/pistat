// Package procfs reads the small kernel-exported files under /proc and /sys.
//
// Every read goes through an fs.FS rooted at the filesystem root, so collectors
// can be pointed at a directory of captured fixtures and tested on any
// platform. Paths are therefore unrooted and slash-separated: "proc/stat", not
// "/proc/stat".
package procfs

import (
	"errors"
	"io"
	"io/fs"
)

// Reader reads kernel-exported files, reusing a single buffer across calls.
//
// Files under /proc and /sys report a size of zero, so they cannot be read
// into one correctly sized allocation. Reader grows a buffer to the high-water
// mark of everything it has read and then stops allocating, so after the first
// tick the only allocations left on the sampler's path are the ones fs.FS.Open
// makes internally.
//
// A Reader is not safe for concurrent use.
type Reader struct {
	fsys fs.FS
	buf  []byte
}

const initialBufSize = 8192

func NewReader(fsys fs.FS) *Reader {
	return &Reader{fsys: fsys, buf: make([]byte, 0, initialBufSize)}
}

// Read returns the contents of name.
//
// The returned slice is owned by the Reader and is invalidated by the next
// call to Read. Callers that need to retain the data must copy it.
func (r *Reader) Read(name string) ([]byte, error) {
	f, err := r.fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r.buf = r.buf[:0]
	for {
		if len(r.buf) == cap(r.buf) {
			r.buf = append(r.buf, 0)[:len(r.buf)]
		}

		n, err := f.Read(r.buf[len(r.buf):cap(r.buf)])
		r.buf = r.buf[:len(r.buf)+n]

		if err != nil {
			if errors.Is(err, io.EOF) {
				return r.buf, nil
			}
			return nil, err
		}
	}
}

// Exists reports whether name can be opened.
func Exists(fsys fs.FS, name string) bool {
	f, err := fsys.Open(name)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
