package web

import (
	"embed"
	"io/fs"
)

//go:embed all:admin/dist
var adminDist embed.FS

// AdminDistFS returns the embedded production build of the React 19 GoPress Admin SPA.
func AdminDistFS() fs.FS {
	sub, err := fs.Sub(adminDist, "admin/dist")
	if err != nil {
		return adminDist
	}
	return sub
}
