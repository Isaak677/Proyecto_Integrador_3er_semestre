// Package servidor es el lado servidor del sistema (diagrama de clases, Fase 3): la clase Servidor
// atiende las peticiones de los clientes y la clase Listado guarda los videos.
package servidor

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"app-go/internal/audit"
	"app-go/internal/auth"
	"app-go/internal/config"
	"app-go/internal/progreso"
	"app-go/internal/web"
)

// Servidor atiende las peticiones de videos. No guarda contraseñas: cada petición protegida se
// valida con el servicio de autenticación (FastAPI).
type Servidor struct {
	puerto       int
	direccion    string
	baseDeVideos *Listado
	avance       *progreso.Store
	usuarios     Directorio // opcional: permite listar a quienes aún no empezaron en los reportes
	registro     *audit.Logger
	validador    auth.Validador
	maxBytes     int64
	reloj        func() time.Time // opcional: reloj para pruebas
	interfaz     *Web             // página web (opcional)

	rutas  http.Handler
	unaVez sync.Once
}

// Nuevo prepara el servidor con la configuración recibida; devuelve un error claro si algo no es válido.
func Nuevo(cfg config.Servidor) (*Servidor, error) {
	puerto, err := strconv.Atoi(cfg.Puerto)
	if err != nil || puerto < 1 || puerto > 65535 {
		return nil, fmt.Errorf("PORT inválido %q: escriba un número entre 1 y 65535", cfg.Puerto)
	}
	registro, err := audit.Abrir(cfg.ArchivoLog)
	if err != nil {
		return nil, fmt.Errorf("no se pudo abrir el registro %q: %w", cfg.ArchivoLog, err)
	}
	listado, err := NuevoListado(cfg.DirDatos)
	if err != nil {
		registro.Cerrar()
		return nil, fmt.Errorf("no se pudo abrir la carpeta de datos %q: %w", cfg.DirDatos, err)
	}
	avance, err := progreso.Abrir(cfg.DirDatos)
	if err != nil {
		registro.Cerrar()
		return nil, fmt.Errorf("no se pudo leer el avance de las capacitaciones: %w", err)
	}
	fastapi := auth.NuevoClienteHTTP(cfg.AuthURL)
	return &Servidor{
		puerto: puerto, direccion: cfg.BindAddr, baseDeVideos: listado, avance: avance,
		usuarios: fastapi, registro: registro, validador: fastapi, maxBytes: cfg.MaxMB << 20,
		interfaz: &Web{AuthURL: cfg.AuthURL, AuthPublica: cfg.AuthPublica, HTTP: &http.Client{Timeout: 5 * time.Second},
			Log: registro, Validar: fastapi, Estaticos: web.Estaticos()},
	}, nil
}

// Cerrar libera el registro de eventos.
func (sv *Servidor) Cerrar() { sv.registro.Cerrar() }

// Iniciar pone el servidor a escuchar; solo regresa si ocurre un error (por ejemplo, puerto ocupado).
func (sv *Servidor) Iniciar() error {
	dir := net.JoinHostPort(sv.direccion, strconv.Itoa(sv.puerto))
	srv := &http.Server{
		Addr:              dir,
		Handler:           http.HandlerFunc(sv.AtenderPeticion),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	fmt.Printf("Servidor de videos: abra http://%s en el navegador\n", dir)
	return srv.ListenAndServe()
}

// AtenderPeticion recibe cada petición HTTP y la envía a la operación que corresponde.
func (sv *Servidor) AtenderPeticion(w http.ResponseWriter, r *http.Request) {
	sv.unaVez.Do(func() {
		mux := http.NewServeMux()
		sv.registrar(mux)
		if sv.interfaz != nil {
			sv.interfaz.Registrar(mux)
		}
		sv.rutas = mux
	})
	sv.rutas.ServeHTTP(w, r)
}

func (sv *Servidor) ahora() time.Time {
	if sv.reloj != nil {
		return sv.reloj()
	}
	return time.Now()
}

// registrar conecta las rutas de videos y reportes.
func (sv *Servidor) registrar(mux *http.ServeMux) {
	mux.HandleFunc("/videos", auth.ConSesion(sv.validador, sv.registro, sv.coleccion))
	mux.HandleFunc("/videos/", auth.ConSesion(sv.validador, sv.registro, sv.elemento))
	mux.HandleFunc("/media/", sv.enlaceDirecto)
	mux.HandleFunc("/reportes/capacitacion", auth.ConSesion(sv.validador, sv.registro, sv.reporteJSON))
	mux.HandleFunc("/reportes/capacitacion.csv", auth.ConSesion(sv.validador, sv.registro, sv.reporteCSV))
	mux.HandleFunc("/reportes/capacitacion.xlsx", auth.ConSesion(sv.validador, sv.registro, sv.reporteXLSX))
}
