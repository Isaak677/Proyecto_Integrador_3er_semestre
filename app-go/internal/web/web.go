// Package web contiene los archivos de la interfaz web, incrustados en el ejecutable.
package web

import (
	"embed"
	"io/fs"
)

//go:embed static
var contenido embed.FS

// Estaticos devuelve el contenido de la carpeta static.
func Estaticos() fs.FS {
	sub, err := fs.Sub(contenido, "static")
	if err != nil {
		panic(err)
	}
	return sub
}
