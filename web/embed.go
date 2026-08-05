// Package web carries the built front-end into the binary.
//
// web/dist is a committed build artefact so that `go build` alone produces a
// working binary. Regenerate it with `go run ./web/bundler` after changing
// anything under web/src.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var bundle embed.FS

// FS returns the built front-end rooted at its index.
func FS() fs.FS {
	// The path is a compile-time literal that go:embed has already validated,
	// so this cannot fail at run time.
	sub, err := fs.Sub(bundle, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
