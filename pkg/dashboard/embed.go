package dashboard

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var staticFiles embed.FS

func GetStaticFS() fs.FS {
	fsys, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	return fsys
}
