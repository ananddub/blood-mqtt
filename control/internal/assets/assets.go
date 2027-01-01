// Package assets holds the broker core and the built dashboard. build.sh fills
// files/ before the platform is compiled.
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:files
var files embed.FS

// Core is the built-in broker binary, nil when none was built in.
func Core() []byte {
	raw, err := files.ReadFile("files/core")
	if err != nil {
		return nil
	}
	return raw
}

// Web is the built dashboard.
func Web() (fs.FS, error) { return fs.Sub(files, "files/web") }
