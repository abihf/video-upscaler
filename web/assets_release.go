//go:build release

package dashboard

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var bundled embed.FS

var Assets, _ = fs.Sub(bundled, "dist")
