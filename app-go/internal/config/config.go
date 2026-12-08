// Package config lee la configuración desde variables de entorno.
package config

import (
	"os"
	"strconv"
)

// Servidor agrupa los parámetros del servidor de videos.
type Servidor struct {
	AuthURL     string // URL del servicio FastAPI, vista desde este servidor
	AuthPublica string // URL de FastAPI vista desde el navegador (inicio de sesión de la web)
	BindAddr    string // IP donde escucha (la de su VLAN en el despliegue real)
	Puerto      string
	DirDatos    string // carpeta con videos y metadatos
	ArchivoLog  string
	MaxMB       int64 // tamaño máximo de subida en MB
}

// Cliente agrupa los parámetros del cliente de consola.
type Cliente struct {
	AuthURL     string
	ServidorURL string
	Descargas   string // carpeta donde se guardan los videos descargados
}

// Obtener devuelve el valor de la variable o un valor por defecto.
func Obtener(nombre, def string) string {
	if v := os.Getenv(nombre); v != "" {
		return v
	}
	return def
}

func obtenerInt(nombre string, def int64) int64 {
	if v, err := strconv.ParseInt(os.Getenv(nombre), 10, 64); err == nil && v > 0 {
		return v
	}
	return def
}

// CargarServidor construye la configuración del servidor.
func CargarServidor() Servidor {
	return Servidor{
		AuthURL:     Obtener("AUTH_URL", "http://127.0.0.1:8000"),
		AuthPublica: Obtener("AUTH_URL_PUBLICA", Obtener("AUTH_URL", "http://127.0.0.1:8000")),
		BindAddr:    Obtener("BIND_ADDR", "127.0.0.1"),
		Puerto:      Obtener("PORT", "9000"),
		DirDatos:    Obtener("DATA_DIR", "datos"),
		ArchivoLog:  Obtener("LOG_FILE", "video.log"),
		MaxMB:       obtenerInt("MAX_UPLOAD_MB", 50),
	}
}

// CargarCliente construye la configuración del cliente.
func CargarCliente() Cliente {
	return Cliente{
		AuthURL:     Obtener("AUTH_URL", "http://127.0.0.1:8000"),
		ServidorURL: Obtener("SERVIDOR_URL", "http://127.0.0.1:9000"),
		Descargas:   Obtener("DESCARGAS_DIR", "descargas"),
	}
}
