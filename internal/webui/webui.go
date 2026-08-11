package webui

import (
	"embed"
	"io/fs"
	"log"
)

//go:embed web
var embedded embed.FS

func Files() fs.FS {
	sub, err := fs.Sub(embedded, "web")
	if err != nil {
		log.Fatal(err)
	}
	return sub
}
