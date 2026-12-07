// Package auth valida sesiones consultando al servicio de autenticación (FastAPI).
// El servidor no guarda sesiones ni contraseñas: el rol sale SOLO de la respuesta de ese servicio.
package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"app-go/internal/audit"
)

// Sesion es la identidad que confirma el servicio de autenticación.
type Sesion struct {
	Usuario string `json:"usuario"`
	Rol     string `json:"rol"`
}

// Validador comprueba un token y devuelve la sesión o un código HTTP de error.
type Validador interface {
	Validar(token string) (*Sesion, int)
}

// ClienteHTTP implementa Validador llamando a POST /auth/validar.
type ClienteHTTP struct {
	URL  string
	HTTP *http.Client
}

// NuevoClienteHTTP crea el validador con un timeout corto.
func NuevoClienteHTTP(url string) *ClienteHTTP {
	return &ClienteHTTP{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: 3 * time.Second}}
}

// Validar falla cerrado: si el servicio no responde, se deniega (503).
func (c *ClienteHTTP) Validar(token string) (*Sesion, int) {
	cuerpo, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return nil, http.StatusInternalServerError
	}
	resp, err := c.HTTP.Post(c.URL+"/auth/validar", "application/json", bytes.NewReader(cuerpo))
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, http.StatusUnauthorized
	}
	var s Sesion
	if json.NewDecoder(resp.Body).Decode(&s) != nil || s.Usuario == "" {
		return nil, http.StatusUnauthorized
	}
	return &s, http.StatusOK
}

// Empleados pide al servicio de autenticación la lista de cuentas con rol «empleado».
// Solo funciona con el token de un administrador (el servicio lo exige).
func (c *ClienteHTTP) Empleados(token string) ([]string, error) {
	req, err := http.NewRequest("GET", c.URL+"/auth/usuarios", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("el servicio de autenticación no entregó la lista de usuarios")
	}
	var lista []struct {
		Usuario string `json:"usuario"`
		Rol     string `json:"rol"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&lista); err != nil {
		return nil, err
	}
	var out []string
	for _, u := range lista {
		if u.Rol == "empleado" {
			out = append(out, u.Usuario)
		}
	}
	return out, nil
}

// Manejador es un handler que ya recibe la sesión validada.
type Manejador func(http.ResponseWriter, *http.Request, *Sesion)

// ExtraerToken lee el token de "Authorization: Bearer" o de la cookie "sesion".
func ExtraerToken(r *http.Request) string {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	if c, err := r.Cookie("sesion"); err == nil {
		return c.Value
	}
	return ""
}

// EscribirJSON responde con el valor en formato JSON. Si no se puede enviar (por ejemplo, el cliente
// cerró la conexión), el error queda en el registro estándar.
func EscribirJSON(w http.ResponseWriter, codigo int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(codigo)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("no se pudo enviar la respuesta: %v", err)
	}
}

// Responder escribe una respuesta JSON {"detalle": ...}.
func Responder(w http.ResponseWriter, codigo int, detalle string) {
	EscribirJSON(w, codigo, map[string]string{"detalle": detalle})
}

// ConSesion exige sesión válida. Ignora (y registra) cualquier rol enviado por el cliente (C-05).
func ConSesion(v Validador, log *audit.Logger, siguiente Manejador) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rolEnviado := r.Header.Get("X-Rol"); rolEnviado != "" {
			log.Registrar("ROL_ENVIADO_IGNORADO", "ruta="+r.URL.Path, "rol_enviado="+rolEnviado)
		}
		token := ExtraerToken(r)
		if token == "" {
			log.Registrar("ACCESO_DENEGADO", "motivo=sin_sesion", "ruta="+r.URL.Path)
			Responder(w, http.StatusUnauthorized, "Sesión requerida")
			return
		}
		s, codigo := v.Validar(token)
		if s == nil {
			if codigo == http.StatusServiceUnavailable {
				log.Registrar("ACCESO_DENEGADO", "motivo=servicio_auth_no_disponible", "ruta="+r.URL.Path)
				Responder(w, codigo, "Servicio de autenticación no disponible")
				return
			}
			log.Registrar("ACCESO_DENEGADO", "motivo=sesion_invalida", "ruta="+r.URL.Path)
			Responder(w, codigo, "Sesión inválida o vencida")
			return
		}
		siguiente(w, r, s)
	}
}
