package servidor

import (
	"encoding/json"
	"html"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"app-go/internal/audit"
	"app-go/internal/auth"
)

const maxSesionSeg = 8 * 3600 // igual que el servicio de autenticación

// Web sirve la interfaz web. El inicio de sesión lo hace la página directamente con el servicio
// FastAPI: este servidor nunca recibe contraseñas, solo el token que FastAPI ya emitió, y lo guarda
// en una cookie HttpOnly + SameSite=Strict (el JavaScript no la puede leer).
type Web struct {
	AuthURL     string // FastAPI visto desde este servidor (cierre de sesión)
	AuthPublica string // FastAPI visto desde el navegador (inicio de sesión)
	HTTP        *http.Client
	Log         *audit.Logger
	Validar     auth.Validador
	Estaticos   fs.FS
}

// Registrar conecta las rutas de la interfaz.
func (wb *Web) Registrar(mux *http.ServeMux) {
	mux.HandleFunc("/", wb.indice)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(wb.Estaticos))))
	mux.HandleFunc("/api/sesion", wb.sesion)
	mux.HandleFunc("/api/logout", wb.logout)
	mux.HandleFunc("/api/yo", auth.ConSesion(wb.Validar, wb.Log, wb.yo))
}

// origenDe devuelve «esquema://host:puerto» de una dirección http(s), o "" si no es válida.
func origenDe(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (wb *Web) indice(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		auth.Responder(w, http.StatusNotFound, "Ruta no encontrada")
		return
	}
	b, err := fs.ReadFile(wb.Estaticos, "index.html")
	if err != nil {
		auth.Responder(w, http.StatusInternalServerError, "Error interno")
		return
	}
	// La página solo puede conectarse a sí misma y al servicio de autenticación configurado.
	origen := origenDe(wb.AuthPublica)
	conectar := "'self'"
	if origen != "" {
		conectar += " " + origen
	}
	cab := w.Header()
	cab.Set("Content-Type", "text/html; charset=utf-8")
	cab.Set("Content-Security-Policy", "default-src 'self'; connect-src "+conectar+"; frame-ancestors 'none'; form-action 'self'")
	cab.Set("X-Content-Type-Options", "nosniff")
	cab.Set("X-Frame-Options", "DENY")
	cab.Set("Cache-Control", "no-store")
	if _, err := io.WriteString(w, strings.Replace(string(b), "{{AUTH_URL}}", html.EscapeString(origen), 1)); err != nil {
		log.Printf("no se pudo enviar la página: %v", err)
	}
}

func (wb *Web) cookie(valor string, maxAge int, r *http.Request) *http.Cookie {
	return &http.Cookie{
		Name: "sesion", Value: valor, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	}
}

// sesion recibe el token que la página obtuvo de FastAPI, comprueba que sea válido y lo guarda en la cookie.
func (wb *Web) sesion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	// Exigir JSON obliga a otros sitios a pasar por CORS, que este servidor no concede.
	if tipo, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || tipo != "application/json" {
		auth.Responder(w, http.StatusUnsupportedMediaType, "Se esperaba contenido JSON")
		return
	}
	var cuerpo struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&cuerpo); err != nil || cuerpo.Token == "" || len(cuerpo.Token) > 2048 {
		auth.Responder(w, http.StatusBadRequest, "Solicitud inválida")
		return
	}
	s, codigo := wb.Validar.Validar(cuerpo.Token)
	if s == nil {
		wb.Log.Registrar("SESION_WEB", "resultado=rechazada")
		if codigo == http.StatusServiceUnavailable {
			auth.Responder(w, codigo, "Servicio de autenticación no disponible")
			return
		}
		auth.Responder(w, http.StatusUnauthorized, "Sesión inválida o vencida")
		return
	}
	http.SetCookie(w, wb.cookie(cuerpo.Token, maxSesionSeg, r))
	wb.Log.Registrar("SESION_WEB", "resultado=200", "rol="+s.Rol)
	auth.EscribirJSON(w, http.StatusOK, s) // usuario y rol; el token no se devuelve
}

// logout invalida el token en el servicio de autenticación y borra la cookie.
func (wb *Web) logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	if token := auth.ExtraerToken(r); token != "" {
		if req, err := http.NewRequest("POST", strings.TrimRight(wb.AuthURL, "/")+"/auth/logout", nil); err == nil {
			req.Header.Set("Authorization", "Bearer "+token)
			if resp, err := wb.HTTP.Do(req); err == nil {
				resp.Body.Close()
			}
		}
	}
	http.SetCookie(w, wb.cookie("", -1, r))
	auth.Responder(w, http.StatusOK, "Sesión cerrada")
}

// yo devuelve el usuario y rol de la sesión actual (para mostrarlos en la página).
func (wb *Web) yo(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	auth.EscribirJSON(w, http.StatusOK, s)
}
