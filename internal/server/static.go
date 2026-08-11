package server

import (
	"io/fs"

	"github.com/rudnibh/rewind/internal/webui"
)

func staticFiles() fs.FS {
	return webui.Files()
}
