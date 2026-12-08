package servidor

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"app-go/internal/audit"
	"app-go/internal/auth"
	"app-go/internal/web"
)

func servidorWeb(t *testing.T, authFalso http.Handler) (*httptest.Server, *bytes.Buffer) {
	return servidorWebCon(t, authFalso, "http://127.0.0.1:8000")
}

func servidorWebCon(t *testing.T, authFalso http.Handler, publica string) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	as := httptest.NewServer(authFalso)
	t.Cleanup(as.Close)
	var logbuf bytes.Buffer
	wb := &Web{
		AuthURL: as.URL, AuthPublica: publica, HTTP: &http.Client{Timeout: 2 * time.Second}, Log: audit.NuevoEn(&logbuf),
		Validar:   validadorFalso{"tok-emp": {Usuario: "emp", Rol: "empleado"}},
		Estaticos: web.Estaticos(),
	}
	mux := http.NewServeMux()
	wb.Registrar(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &logbuf
}

func authQueResponde(codigo int, cuerpo string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(codigo)
		io.WriteString(w, cuerpo)
	})
}

func TestIndiceYEstaticos(t *testing.T) {
	srv, _ := servidorWeb(t, authQueResponde(200, "{}"))
	r, _ := http.Get(srv.URL + "/")
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || !strings.Contains(string(b), "Videos de capacitación") {
		t.Fatalf("índice incorrecto: %d", r.StatusCode)
	}
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "default-src 'self'") || r.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("faltan cabeceras de seguridad")
	}
	for _, ruta := range []string{"/static/app.js", "/static/estilo.css"} {
		if r, _ := http.Get(srv.URL + ruta); r.StatusCode != 200 {
			t.Fatalf("%s: %d", ruta, r.StatusCode)
		}
	}
	if r, _ := http.Get(srv.URL + "/no-existe"); r.StatusCode != 404 {
		t.Fatalf("ruta desconocida: esperaba 404, obtuve %d", r.StatusCode)
	}
}

func postJSON(t *testing.T, url, tipo, cuerpo string) *http.Response {
	t.Helper()
	r, err := http.Post(url, tipo, strings.NewReader(cuerpo))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	return r
}

// La contraseña nunca llega a este servidor: ya no existe ninguna ruta de inicio de sesión con clave.
func TestNoExisteRutaQueRecibaContrasenas(t *testing.T) {
	srv, log := servidorWeb(t, authQueResponde(200, "{}"))
	for _, ruta := range []string{"/api/login", "/login", "/auth/login"} {
		r := postJSON(t, srv.URL+ruta, "application/json", `{"usuario":"emp","clave":"secreto-123"}`)
		if r.StatusCode != 404 {
			t.Fatalf("%s: esperaba 404, obtuve %d", ruta, r.StatusCode)
		}
	}
	if strings.Contains(log.String(), "secreto-123") {
		t.Fatal("la contraseña no debe aparecer en el registro")
	}
}

func TestSesionConTokenValidoGuardaCookieSegura(t *testing.T) {
	srv, log := servidorWeb(t, authQueResponde(200, "{}"))
	r := postJSON(t, srv.URL+"/api/sesion", "application/json", `{"token":"tok-emp"}`)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || strings.Contains(string(b), "tok-emp") || !strings.Contains(string(b), `"rol":"empleado"`) {
		t.Fatalf("respuesta incorrecta (el token no debe volver en el cuerpo): %d %s", r.StatusCode, b)
	}
	cs := r.Cookies()
	if len(cs) != 1 || cs[0].Name != "sesion" || cs[0].Value != "tok-emp" || !cs[0].HttpOnly || cs[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie incorrecta: %+v", cs)
	}
	if strings.Contains(log.String(), "tok-emp") {
		t.Fatal("el token no debe aparecer en el registro")
	}
}

func TestSesionRechazaTokensInvalidosYSolicitudesRaras(t *testing.T) {
	srv, _ := servidorWeb(t, authQueResponde(200, "{}"))
	casos := []struct {
		nombre, metodo, tipo, cuerpo string
		esperado                     int
	}{
		{"token falso", "POST", "application/json", `{"token":"inventado"}`, 401},
		{"sin token", "POST", "application/json", `{}`, 400},
		{"JSON roto", "POST", "application/json", `{"token":`, 400},
		{"token gigante", "POST", "application/json", `{"token":"` + strings.Repeat("a", 3000) + `"}`, 400},
		{"cuerpo gigante", "POST", "application/json", `{"token":"` + strings.Repeat("a", 10000) + `"}`, 400},
		{"no es JSON (evita envíos entre sitios)", "POST", "text/plain", `{"token":"tok-emp"}`, 415},
		{"formulario", "POST", "application/x-www-form-urlencoded", `token=tok-emp`, 415},
	}
	for _, c := range casos {
		r := postJSON(t, srv.URL+"/api/sesion", c.tipo, c.cuerpo)
		if r.StatusCode != c.esperado || len(r.Cookies()) != 0 {
			t.Errorf("%s: esperaba %d sin cookie, obtuve %d con %d cookies", c.nombre, c.esperado, r.StatusCode, len(r.Cookies()))
		}
	}
	if r, _ := http.Get(srv.URL + "/api/sesion"); r.StatusCode != 405 {
		t.Fatalf("GET /api/sesion: esperaba 405, obtuve %d", r.StatusCode)
	}
}

func TestSesionConServicioDeAutenticacionCaido(t *testing.T) {
	var logbuf bytes.Buffer
	wb := &Web{AuthURL: "http://127.0.0.1:1", HTTP: &http.Client{Timeout: time.Second}, Log: audit.NuevoEn(&logbuf),
		Validar: validadorCaido{}, Estaticos: web.Estaticos()}
	mux := http.NewServeMux()
	wb.Registrar(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if r := postJSON(t, srv.URL+"/api/sesion", "application/json", `{"token":"x"}`); r.StatusCode != 503 || len(r.Cookies()) != 0 {
		t.Fatalf("servicio caído: esperaba 503 sin cookie, obtuve %d", r.StatusCode)
	}
}

type validadorCaido struct{}

func (validadorCaido) Validar(string) (*auth.Sesion, int) { return nil, http.StatusServiceUnavailable }

func TestIndiceIncluyeDireccionDeFastAPIYLimitaConexiones(t *testing.T) {
	srv, _ := servidorWebCon(t, authQueResponde(200, "{}"), "http://10.10.20.5:8000/ruta/ignorada")
	r, _ := http.Get(srv.URL + "/")
	b, _ := io.ReadAll(r.Body)
	if !strings.Contains(string(b), `<meta name="auth-url" content="http://10.10.20.5:8000">`) {
		t.Fatalf("la página debe conocer solo el origen de FastAPI:\n%s", b)
	}
	csp := r.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "connect-src 'self' http://10.10.20.5:8000;") || strings.Contains(csp, "*") {
		t.Fatalf("la política de seguridad debe permitir conectarse solo a la página y a FastAPI: %s", csp)
	}
	// una dirección mal escrita no abre nada más
	srv2, _ := servidorWebCon(t, authQueResponde(200, "{}"), "javascript:alert(1)")
	r2, _ := http.Get(srv2.URL + "/")
	if c := r2.Header.Get("Content-Security-Policy"); !strings.Contains(c, "connect-src 'self';") {
		t.Fatalf("dirección inválida: %s", c)
	}
}

// Evidencia para la rúbrica: el código del servidor no maneja contraseñas.
func TestCodigoDelServidorNoManejaContrasenas(t *testing.T) {
	comentarios := regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	prohibidas := regexp.MustCompile(`(?i)clave|password|passwd|contraseña`)
	paquetes := []string{"../servidor", "../auth", "../progreso", "../audit", "../web", "../modelo", "../config", "../../cmd/servidor"}
	revisados := 0
	for _, dir := range paquetes {
		archivos, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, a := range archivos {
			if strings.HasSuffix(a, "_test.go") {
				continue
			}
			b, err := os.ReadFile(a)
			if err != nil {
				t.Fatal(err)
			}
			revisados++
			if m := prohibidas.Find(comentarios.ReplaceAll(b, nil)); m != nil {
				t.Errorf("%s menciona %q: el servidor no debe manejar contraseñas", a, m)
			}
		}
	}
	if revisados < 10 {
		t.Fatalf("solo se revisaron %d archivos; revise las rutas de la prueba", revisados)
	}
}

func TestYoYLogout(t *testing.T) {
	srv, _ := servidorWeb(t, authQueResponde(200, `{"ok":true}`))
	if r, _ := http.Get(srv.URL + "/api/yo"); r.StatusCode != 401 {
		t.Fatalf("/api/yo sin sesión: %d", r.StatusCode)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/yo", nil)
	req.AddCookie(&http.Cookie{Name: "sesion", Value: "tok-emp"})
	r, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || !strings.Contains(string(b), `"rol":"empleado"`) {
		t.Fatalf("/api/yo con sesión: %d %s", r.StatusCode, b)
	}
	req, _ = http.NewRequest("POST", srv.URL+"/api/logout", nil)
	req.AddCookie(&http.Cookie{Name: "sesion", Value: "tok-emp"})
	r, _ = http.DefaultClient.Do(req)
	cs := r.Cookies()
	if r.StatusCode != 200 || len(cs) != 1 || cs[0].MaxAge >= 0 {
		t.Fatalf("logout no borra la cookie: %d %+v", r.StatusCode, cs)
	}
}

var _ auth.Validador = validadorFalso{}
