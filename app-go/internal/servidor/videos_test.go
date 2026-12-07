package servidor

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app-go/internal/audit"
	"app-go/internal/auth"
	"app-go/internal/modelo"
	"app-go/internal/progreso"
)

type validadorFalso map[string]*auth.Sesion

func (v validadorFalso) Validar(t string) (*auth.Sesion, int) {
	if s, ok := v[t]; ok {
		return s, http.StatusOK
	}
	return nil, http.StatusUnauthorized
}

var mp4Falso = append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte{1}, 200)...)

func nuevoServidor(t *testing.T, max int64) (*httptest.Server, *bytes.Buffer) {
	return nuevoServidorCon(t, max, nil)
}

func nuevoServidorCon(t *testing.T, max int64, ajustar func(*Servidor)) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	st, err := NuevoListado(dir)
	if err != nil {
		t.Fatal(err)
	}
	av, err := progreso.Abrir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var logbuf bytes.Buffer
	h := &Servidor{
		baseDeVideos: st, avance: av, registro: audit.NuevoEn(&logbuf), maxBytes: max,
		validador: validadorFalso{
			"tok-emp":  {Usuario: "emp", Rol: "empleado"},
			"tok-emp2": {Usuario: "emp2", Rol: "empleado"},
			"tok-adm":  {Usuario: "adm", Rol: "administrador"},
		},
	}
	if ajustar != nil {
		ajustar(h)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.AtenderPeticion))
	t.Cleanup(srv.Close)
	return srv, &logbuf
}

func peticion(t *testing.T, metodo, url, token string, cuerpo io.Reader, tipo string, extra map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(metodo, url, cuerpo)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if tipo != "" {
		req.Header.Set("Content-Type", tipo)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func multipartVideo(contenido []byte, titulo string) (*bytes.Buffer, string) {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("titulo", titulo)
	mw.WriteField("categoria", "seguridad")
	fw, _ := mw.CreateFormFile("archivo", "x.mp4")
	fw.Write(contenido)
	mw.Close()
	return &b, mw.FormDataContentType()
}

func subir(t *testing.T, srv *httptest.Server, token string, contenido []byte, titulo string, extra map[string]string) *http.Response {
	cuerpo, tipo := multipartVideo(contenido, titulo)
	return peticion(t, "POST", srv.URL+"/videos", token, cuerpo, tipo, extra)
}

func TestSinSesion401(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<20)
	for _, tok := range []string{"", "token-falso"} {
		if c := peticion(t, "GET", srv.URL+"/videos", tok, nil, "", nil).StatusCode; c != 401 {
			t.Fatalf("token %q: esperaba 401, obtuve %d", tok, c)
		}
	}
}

func TestEmpleadoNoPuedeSubirNiEliminar(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<20)
	if c := subir(t, srv, "tok-emp", mp4Falso, "x", nil).StatusCode; c != 403 {
		t.Fatalf("subida de empleado: esperaba 403, obtuve %d", c)
	}
	if c := peticion(t, "DELETE", srv.URL+"/videos/v-abc", "tok-emp", nil, "", nil).StatusCode; c != 403 {
		t.Fatalf("eliminación de empleado: esperaba 403, obtuve %d", c)
	}
}

func TestRolEnviadoPorClienteSeIgnora(t *testing.T) {
	srv, log := nuevoServidor(t, 1<<20)
	c := subir(t, srv, "tok-emp", mp4Falso, "x", map[string]string{"X-Rol": "administrador"}).StatusCode
	if c != 403 {
		t.Fatalf("esperaba 403, obtuve %d", c)
	}
	if !strings.Contains(log.String(), "ROL_ENVIADO_IGNORADO") {
		t.Fatal("no se registró ROL_ENVIADO_IGNORADO")
	}
}

func TestCicloCompleto(t *testing.T) {
	srv, log := nuevoServidor(t, 1<<20)

	resp := subir(t, srv, "tok-adm", mp4Falso, "Inducción", nil)
	if resp.StatusCode != 201 {
		t.Fatalf("subida: esperaba 201, obtuve %d", resp.StatusCode)
	}
	var v modelo.Video
	json.NewDecoder(resp.Body).Decode(&v)
	if v.ID == "" || v.SubidoPor != "adm" || math.Abs(v.PesoMB*bytesPorMB-float64(len(mp4Falso))) > 1 {
		t.Fatalf("metadatos incorrectos: %+v", v)
	}

	var lista []modelo.Video
	json.NewDecoder(peticion(t, "GET", srv.URL+"/videos?categoria=seguridad", "tok-emp", nil, "", nil).Body).Decode(&lista)
	if len(lista) != 1 || lista[0].ID != v.ID {
		t.Fatalf("listado incorrecto: %+v", lista)
	}

	ver := peticion(t, "GET", srv.URL+"/videos/"+v.ID, "tok-emp", nil, "", nil)
	cuerpo, _ := io.ReadAll(ver.Body)
	if ver.StatusCode != 200 || ver.Header.Get("Content-Type") != "video/mp4" || !bytes.Equal(cuerpo, mp4Falso) {
		t.Fatalf("consulta incorrecta: %d %s", ver.StatusCode, ver.Header.Get("Content-Type"))
	}
	desc := peticion(t, "GET", srv.URL+"/videos/"+v.ID+"/descargar", "tok-emp", nil, "", nil)
	if !strings.HasPrefix(desc.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal("falta Content-Disposition: attachment")
	}
	if c := peticion(t, "GET", srv.URL+"/videos/"+v.ID+"/info", "tok-emp", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("info: %d", c)
	}

	if c := peticion(t, "DELETE", srv.URL+"/videos/"+v.ID, "tok-adm", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("eliminar: %d", c)
	}
	if c := peticion(t, "GET", srv.URL+"/videos/"+v.ID, "tok-emp", nil, "", nil).StatusCode; c != 404 {
		t.Fatalf("tras eliminar esperaba 404, obtuve %d", c)
	}
	for _, ev := range []string{"VIDEO_SUBIDA", "VIDEO_LISTADO", "VIDEO_CONSULTA", "VIDEO_DESCARGA", "VIDEO_ELIMINADO"} {
		if !strings.Contains(log.String(), ev) {
			t.Errorf("no se registró %s", ev)
		}
	}
}

func TestSubidaInvalida(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<10)
	if c := subir(t, srv, "tok-adm", []byte("esto es texto, no un video........"), "x", nil).StatusCode; c != 400 {
		t.Fatalf("no-MP4: esperaba 400, obtuve %d", c)
	}
	if c := subir(t, srv, "tok-adm", mp4Falso, "   ", nil).StatusCode; c != 400 {
		t.Fatalf("sin título: esperaba 400, obtuve %d", c)
	}
	grande := append(append([]byte{}, mp4Falso[:12]...), bytes.Repeat([]byte{1}, 4<<10)...)
	if c := subir(t, srv, "tok-adm", grande, "grande", nil).StatusCode; c != 413 && c != 400 {
		t.Fatalf("archivo grande: esperaba 413/400, obtuve %d", c)
	}
}

func TestIDInvalidoYEnlaceDirecto(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<20)
	if c := peticion(t, "GET", srv.URL+"/videos/AB_C", "tok-emp", nil, "", nil).StatusCode; c != 404 {
		t.Fatalf("id inválido: esperaba 404, obtuve %d", c)
	}
	if c := peticion(t, "GET", srv.URL+"/media/x.mp4", "tok-adm", nil, "", nil).StatusCode; c != 403 {
		t.Fatalf("enlace directo: esperaba 403, obtuve %d", c)
	}
}
