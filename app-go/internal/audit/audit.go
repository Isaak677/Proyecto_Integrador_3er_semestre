// Package audit registra eventos de seguridad y uso. Nunca debe recibir contraseñas ni tokens.
package audit

import (
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

// Logger escribe líneas en un archivo y en pantalla de forma segura entre goroutines.
type Logger struct {
	mu sync.Mutex
	w  io.Writer
	f  *os.File
}

// Abrir crea un Logger que escribe en el archivo (permisos 0600) y en pantalla.
func Abrir(ruta string) (*Logger, error) {
	f, err := os.OpenFile(ruta, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &Logger{w: io.MultiWriter(f, os.Stdout), f: f}, nil
}

// NuevoEn crea un Logger sobre cualquier Writer (útil en pruebas).
func NuevoEn(w io.Writer) *Logger { return &Logger{w: w} }

// Cerrar libera el archivo.
func (l *Logger) Cerrar() {
	if l.f != nil {
		l.f.Close()
	}
}

// Registrar escribe "fecha EVENTO campo=valor ...".
func (l *Logger) Registrar(evento string, campos ...string) {
	linea := fmt.Sprintf("%s %s %s", time.Now().Format("2006-01-02 15:04:05"), evento, strings.Join(campos, " "))
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := fmt.Fprintln(l.w, linea); err != nil {
		log.Printf("no se pudo escribir en el registro de eventos: %v", err)
	}
}
