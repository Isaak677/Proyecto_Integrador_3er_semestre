package cliente

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"app-go/internal/config"
	"app-go/internal/modelo"
)

// entorno levanta un FastAPI falso y un servidor de videos falso, y registra lo que cada uno recibe.
type entorno struct {
	auth, videos *httptest.Server
	mu           sync.Mutex
	cuerpoAuth   []string
	cuerpoVideos []string
	publicado    map[string]string
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()
	e := &entorno{publicado: map[string]string{}}
	e.auth = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.cuerpoAuth = append(e.cuerpoAuth, string(b))
		e.mu.Unlock()
		switch r.URL.Path {
		case "/auth/login":
			var in struct{ Usuario, Clave, Codigo string }
			if json.Unmarshal([]byte(strings.ToLower(string(b))), &in) != nil || in.Clave != "buena-clave-123" {
				w.WriteHeader(401)
				io.WriteString(w, `{"detalle":"Credenciales inválidas"}`)
				return
			}
			rol := "empleado"
			if in.Usuario == "adm" {
				rol = "administrador"
			}
			io.WriteString(w, `{"token":"tok-`+in.Usuario+`","rol":"`+rol+`","vence":1}`)
		case "/auth/logout":
			w.WriteHeader(200)
		}
	}))
	e.videos = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.cuerpoVideos = append(e.cuerpoVideos, string(b))
		e.mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b))) // se repone el cuerpo para poder leer el formulario
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
			w.WriteHeader(401)
			io.WriteString(w, `{"detalle":"Sesión requerida"}`)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/videos":
			io.WriteString(w, `[{"id":"v-1","titulo":"Uno","peso_mb":1.5,"categoria":"seguridad"}]`)
		case r.Method == "GET" && r.URL.Path == "/videos/v-1/descargar":
			io.WriteString(w, "CONTENIDO-DEL-VIDEO")
		case r.Method == "POST" && r.URL.Path == "/videos":
			if r.Header.Get("Authorization") != "Bearer tok-adm" {
				w.WriteHeader(403)
				io.WriteString(w, `{"detalle":"Permiso insuficiente"}`)
				return
			}
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				w.WriteHeader(400)
				return
			}
			e.mu.Lock()
			e.publicado["titulo"], e.publicado["categoria"] = r.FormValue("titulo"), r.FormValue("categoria")
			e.mu.Unlock()
			w.WriteHeader(201)
			io.WriteString(w, `{}`)
		case r.Method == "DELETE" && r.URL.Path == "/videos/v-1":
			io.WriteString(w, `{"detalle":"Video eliminado"}`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"detalle":"Video no encontrado"}`)
		}
	}))
	t.Cleanup(e.auth.Close)
	t.Cleanup(e.videos.Close)
	return e
}

func (e *entorno) cliente(t *testing.T) *Cliente {
	return Nuevo(config.Cliente{AuthURL: e.auth.URL, ServidorURL: e.videos.URL, Descargas: filepath.Join(t.TempDir(), "descargas")})
}

func TestIniciarSesionYContrasenaSoloVaAFastAPI(t *testing.T) {
	e := nuevoEntorno(t)
	c := e.cliente(t)
	if err := c.IniciarSesion("emp", "buena-clave-123", ""); err != nil {
		t.Fatal(err)
	}
	if u := c.Usuario(); u.ID != "emp" || u.EsAdmin {
		t.Fatalf("usuario incorrecto: %+v", u)
	}
	if _, err := c.VerListado(); err != nil {
		t.Fatal(err)
	}
	for _, b := range e.cuerpoVideos {
		if strings.Contains(strings.ToLower(b), "buena-clave") {
			t.Fatal("la contraseña no debe llegar al servidor de videos")
		}
	}
	if len(e.cuerpoAuth) == 0 || !strings.Contains(e.cuerpoAuth[0], "buena-clave-123") {
		t.Fatal("la contraseña debe enviarse al servicio de autenticación")
	}
	adm := e.cliente(t)
	if err := adm.IniciarSesion("adm", "buena-clave-123", "123456"); err != nil || !adm.Usuario().EsAdmin {
		t.Fatalf("el administrador debe quedar como tal: %v %+v", err, adm.Usuario())
	}
}

func TestIniciarSesionRechazaYAvisaSinCerrarse(t *testing.T) {
	e := nuevoEntorno(t)
	c := e.cliente(t)
	var api *ErrAPI
	if err := c.IniciarSesion("emp", "mala", ""); !errors.As(err, &api) || api.Codigo != 401 || !strings.Contains(api.Detalle, "Credenciales") {
		t.Fatalf("esperaba ErrAPI 401, obtuve %v", err)
	}
	if c.Usuario().ID != "" {
		t.Fatal("no debe quedar ningún usuario con la sesión rechazada")
	}
	antes := len(e.cuerpoAuth)
	for _, par := range [][2]string{{"", "x"}, {"emp", ""}, {"   ", "x"}} {
		if err := c.IniciarSesion(par[0], par[1], ""); err == nil || !strings.Contains(err.Error(), "escriba") {
			t.Fatalf("datos vacíos deben pedirse sin consultar al servidor: %v", err)
		}
	}
	if len(e.cuerpoAuth) != antes {
		t.Fatal("con datos vacíos no debe llamarse al servicio de autenticación")
	}
	e.auth.Close() // FastAPI caído
	if err := c.IniciarSesion("emp", "buena-clave-123", ""); err == nil || !strings.Contains(err.Error(), "no se pudo conectar con el servicio de inicio de sesión") {
		t.Fatalf("FastAPI caído: esperaba un aviso claro, obtuve %v", err)
	}
}

func TestOperacionesExigenSesion(t *testing.T) {
	c := nuevoEntorno(t).cliente(t)
	if _, err := c.VerListado(); err == nil || !strings.Contains(err.Error(), "iniciar sesión") {
		t.Fatalf("sin sesión debe avisar: %v", err)
	}
	if err := c.Descargar("v-1"); err == nil {
		t.Fatal("sin sesión no debe descargar")
	}
	e := nuevoEntorno(t)
	c = e.cliente(t)
	if err := c.IniciarSesion("emp", "buena-clave-123", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.CerrarSesion(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.VerListado(); err == nil {
		t.Fatal("tras cerrar sesión no debe quedar el token")
	}
}

func TestDescargarGuardaElVideoYRechazaIDsPeligrosos(t *testing.T) {
	e := nuevoEntorno(t)
	c := e.cliente(t)
	if err := c.IniciarSesion("emp", "buena-clave-123", ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Descargar("v-1"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(c.RutaDescarga("v-1")); err != nil || string(b) != "CONTENIDO-DEL-VIDEO" {
		t.Fatalf("archivo descargado incorrecto: %q %v", b, err)
	}
	for _, malo := range []string{"", "../../x", "v 1", "V-1", "a/b", strings.Repeat("a", 60)} {
		if err := c.Descargar(malo); !errors.Is(err, errIDInvalido) {
			t.Errorf("id %q: esperaba errIDInvalido, obtuve %v", malo, err)
		}
	}
	var api *ErrAPI
	if err := c.Descargar("v-9"); !errors.As(err, &api) || api.Codigo != 404 {
		t.Fatalf("video inexistente: esperaba 404, obtuve %v", err)
	}
	if _, err := os.Stat(c.RutaDescarga("v-9")); err == nil {
		t.Fatal("no debe quedar un archivo de un video que no existe")
	}
}

func TestPublicarVideoValidaYEnvia(t *testing.T) {
	e := nuevoEntorno(t)
	adm := e.cliente(t)
	if err := adm.IniciarSesion("adm", "buena-clave-123", "123456"); err != nil {
		t.Fatal(err)
	}
	mp4 := filepath.Join(t.TempDir(), "demo.mp4")
	if err := os.WriteFile(mp4, []byte("....ftypisom....datos"), 0o600); err != nil {
		t.Fatal(err)
	}
	for nombre, caso := range map[string]struct {
		v    modelo.Video
		ruta string
		msg  string
	}{
		"sin título":     {modelo.Video{}, mp4, "título"},
		"no es MP4":      {modelo.Video{Titulo: "x"}, filepath.Join(t.TempDir(), "a.txt"), "MP4"},
		"no existe":      {modelo.Video{Titulo: "x"}, filepath.Join(t.TempDir(), "no.mp4"), "no se pudo abrir"},
		"extensión rara": {modelo.Video{Titulo: "x"}, mp4 + ".exe", "MP4"},
	} {
		if err := adm.PublicarVideo(caso.v, caso.ruta); err == nil || !strings.Contains(err.Error(), caso.msg) {
			t.Errorf("%s: esperaba un error con %q, obtuve %v", nombre, caso.msg, err)
		}
	}
	if err := adm.PublicarVideo(modelo.Video{Titulo: "Seguridad", Descripcion: "d"}, mp4); err != nil {
		t.Fatal(err)
	}
	if e.publicado["titulo"] != "Seguridad" || e.publicado["categoria"] != "general" {
		t.Fatalf("el servidor recibió datos incorrectos: %v", e.publicado)
	}
	emp := e.cliente(t)
	if err := emp.IniciarSesion("emp", "buena-clave-123", ""); err != nil {
		t.Fatal(err)
	}
	var api *ErrAPI
	if err := emp.PublicarVideo(modelo.Video{Titulo: "x"}, mp4); !errors.As(err, &api) || api.Codigo != 403 {
		t.Fatalf("un empleado debe recibir 403: %v", err)
	}
	if err := adm.Eliminar("v-1"); err != nil {
		t.Fatal(err)
	}
	if err := adm.Eliminar("../x"); !errors.Is(err, errIDInvalido) {
		t.Fatalf("id inválido: %v", err)
	}
}

func TestServidorCaidoYMetricas(t *testing.T) {
	e := nuevoEntorno(t)
	c := e.cliente(t)
	var ops []string
	var codigos []int
	c.RegistrarMetricas(func(op string, codigo int, d time.Duration) {
		ops, codigos = append(ops, op), append(codigos, codigo)
		if d < 0 {
			t.Error("duración negativa")
		}
	})
	if err := c.IniciarSesion("emp", "buena-clave-123", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.VerListado(); err != nil {
		t.Fatal(err)
	}
	e.videos.Close() // servidor de videos caído
	if _, err := c.VerListado(); err == nil || !strings.Contains(err.Error(), "no se pudo conectar con el servidor de videos") {
		t.Fatalf("servidor caído: esperaba un aviso claro, obtuve %v", err)
	}
	esperado := []string{"login", "listar", "listar"}
	if strings.Join(ops, ",") != strings.Join(esperado, ",") || codigos[0] != 200 || codigos[1] != 200 || codigos[2] != 0 {
		t.Fatalf("métricas incorrectas: %v %v", ops, codigos)
	}
}

func TestClienteImplementaAccionesVideo(t *testing.T) {
	var _ AccionesVideo = Nuevo(config.Cliente{})
}
