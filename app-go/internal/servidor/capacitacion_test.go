package servidor

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// mp4Con arma un MP4 mínimo (ftyp + moov/mvhd) cuya duración real es la indicada.
func mp4Con(segundos uint32) []byte {
	ftyp := []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 2, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	mvhd := make([]byte, 28)
	binary.BigEndian.PutUint32(mvhd[0:], 28)
	copy(mvhd[4:], "mvhd")
	binary.BigEndian.PutUint32(mvhd[20:], 1) // escala de tiempo: 1 unidad = 1 s
	binary.BigEndian.PutUint32(mvhd[24:], segundos)
	moov := make([]byte, 8)
	binary.BigEndian.PutUint32(moov[0:], uint32(8+len(mvhd)))
	copy(moov[4:], "moov")
	return append(append(ftyp, moov...), mvhd...)
}

type directorioFalso struct{ lista []string }

func (d directorioFalso) Empleados(string) ([]string, error) { return d.lista, nil }

type reloj struct{ t time.Time }

func (r *reloj) ahora() time.Time { return r.t }

func subirVideo(t *testing.T, base, titulo string, contenido []byte) string {
	t.Helper()
	cuerpo, tipo := multipartVideo(contenido, titulo)
	resp := peticion(t, "POST", base+"/videos", "tok-adm", cuerpo, tipo, nil)
	if resp.StatusCode != 201 {
		t.Fatalf("subida: %d", resp.StatusCode)
	}
	var v struct {
		ID       string  `json:"id"`
		Duracion float64 `json:"duracion_seg"`
	}
	json.NewDecoder(resp.Body).Decode(&v)
	return v.ID
}

func estadoDe(t *testing.T, base, token, id string) (bool, string) {
	t.Helper()
	var v struct {
		Completado   bool   `json:"completado"`
		CompletadoEn string `json:"completado_en"`
	}
	json.NewDecoder(peticion(t, "GET", base+"/videos/"+id+"/info", token, nil, "", nil).Body).Decode(&v)
	return v.Completado, v.CompletadoEn
}

func TestCompletarCapacitacion(t *testing.T) {
	rl := &reloj{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	srv, log := nuevoServidorCon(t, 1<<20, func(h *Servidor) { h.reloj = rl.ahora })
	id := subirVideo(t, srv.URL, "Seguridad", mp4Con(100)) // dura 100 s

	// sin haber visto el video no se puede completar
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 400 {
		t.Fatalf("completar sin ver: esperaba 400, obtuve %d", c)
	}
	if ok, _ := estadoDe(t, srv.URL, "tok-emp", id); ok {
		t.Fatal("no debería figurar como completado")
	}

	// empieza a verlo y quiere completarlo enseguida (saltando al final): se rechaza
	peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp", nil, "", nil)
	rl.t = rl.t.Add(5 * time.Second)
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 400 {
		t.Fatalf("completar antes de tiempo: esperaba 400, obtuve %d", c)
	}

	// pasa el tiempo del video (hay peticiones intermedias, como hace el navegador): se acepta
	rl.t = rl.t.Add(60 * time.Second)
	peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp", nil, "", nil)
	rl.t = rl.t.Add(30 * time.Second)
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("completar tras verlo: esperaba 200, obtuve %d", c)
	}
	ok, cuando := estadoDe(t, srv.URL, "tok-emp", id)
	if !ok || cuando == "" {
		t.Fatal("debería figurar como completado, con fecha")
	}
	// completar otra vez es inofensivo
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("completar dos veces: %d", c)
	}
	// el avance es personal: otro empleado sigue pendiente
	if ok, _ := estadoDe(t, srv.URL, "tok-emp2", id); ok {
		t.Fatal("el avance de un usuario no debe verse en otro")
	}
	// y aparece en su lista
	var lista []struct {
		Completado bool `json:"completado"`
	}
	json.NewDecoder(peticion(t, "GET", srv.URL+"/videos", "tok-emp", nil, "", nil).Body).Decode(&lista)
	if len(lista) != 1 || !lista[0].Completado {
		t.Fatalf("la lista no refleja el avance: %+v", lista)
	}
	if !strings.Contains(log.String(), "VIDEO_COMPLETADO") || !strings.Contains(log.String(), "motivo=tiempo_insuficiente") {
		t.Fatal("faltan eventos en el registro")
	}
	if c := peticion(t, "GET", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 405 {
		t.Fatalf("GET /completar: esperaba 405, obtuve %d", c)
	}
	if c := peticion(t, "POST", srv.URL+"/videos/v-noexiste/completar", "tok-emp", nil, "", nil).StatusCode; c != 404 {
		t.Fatalf("video inexistente: esperaba 404, obtuve %d", c)
	}
}

func TestDescargarNoCuentaComoVer(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<20)
	id := subirVideo(t, srv.URL, "x", mp4Falso)
	peticion(t, "GET", srv.URL+"/videos/"+id+"/descargar", "tok-emp", nil, "", nil)
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 400 {
		t.Fatalf("solo descargar no debe permitir completar: %d", c)
	}
}

func TestReporteSoloAdminYConteos(t *testing.T) {
	rl := &reloj{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	srv, _ := nuevoServidorCon(t, 1<<20, func(h *Servidor) {
		h.reloj = rl.ahora
		h.usuarios = directorioFalso{lista: []string{"emp", "emp2", "emp3"}}
	})
	id := subirVideo(t, srv.URL, "=Título peligroso", mp4Con(3))

	for _, tok := range []string{"tok-emp", ""} {
		for _, ruta := range []string{"/reportes/capacitacion", "/reportes/capacitacion.csv"} {
			c := peticion(t, "GET", srv.URL+ruta, tok, nil, "", nil).StatusCode
			if (tok == "" && c != 401) || (tok != "" && c != 403) {
				t.Fatalf("%s con token %q: código %d", ruta, tok, c)
			}
		}
	}

	// emp ve y completa; emp2 solo empieza; emp3 no hace nada
	peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp", nil, "", nil)
	peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp2", nil, "", nil)
	rl.t = rl.t.Add(4 * time.Second)
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("completar: %d", c)
	}

	var rep struct {
		EmpleadosRegistrados *int `json:"empleados_registrados"`
		Videos               []struct {
			Completaron int      `json:"completaron"`
			EnProgreso  int      `json:"en_progreso"`
			SinEmpezar  []string `json:"sin_empezar"`
			Personas    []struct {
				Usuario string `json:"usuario"`
				Estado  string `json:"estado"`
			} `json:"personas"`
		} `json:"videos"`
	}
	json.NewDecoder(peticion(t, "GET", srv.URL+"/reportes/capacitacion", "tok-adm", nil, "", nil).Body).Decode(&rep)
	if rep.EmpleadosRegistrados == nil || *rep.EmpleadosRegistrados != 3 || len(rep.Videos) != 1 {
		t.Fatalf("reporte incorrecto: %+v", rep)
	}
	v := rep.Videos[0]
	if v.Completaron != 1 || v.EnProgreso != 1 || len(v.SinEmpezar) != 1 || v.SinEmpezar[0] != "emp3" || len(v.Personas) != 2 {
		t.Fatalf("conteos incorrectos: %+v", v)
	}

	resp := peticion(t, "GET", srv.URL+"/reportes/capacitacion.csv", "tok-adm", nil, "", nil)
	b, _ := io.ReadAll(resp.Body)
	csv := string(b)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/csv") || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal("cabeceras del CSV incorrectas")
	}
	for _, esperado := range []string{"video_id,titulo,usuario,estado", ",emp,completado,", ",emp2,en_progreso,", ",emp3,sin_empezar,", "'=Título peligroso"} {
		if !strings.Contains(csv, esperado) {
			t.Errorf("el CSV no contiene %q:\n%s", esperado, csv)
		}
	}
}

func TestReporteSinDirectorio(t *testing.T) {
	srv, _ := nuevoServidor(t, 1<<20) // sin servicio que liste empleados
	subirVideo(t, srv.URL, "x", mp4Falso)
	var rep struct {
		EmpleadosRegistrados *int `json:"empleados_registrados"`
		Videos               []struct {
			SinEmpezar []string `json:"sin_empezar"`
		} `json:"videos"`
	}
	json.NewDecoder(peticion(t, "GET", srv.URL+"/reportes/capacitacion", "tok-adm", nil, "", nil).Body).Decode(&rep)
	if rep.EmpleadosRegistrados != nil || rep.Videos[0].SinEmpezar != nil {
		t.Fatal("sin directorio no debe inventarse la lista de pendientes")
	}
}

var _ = http.StatusOK

func TestAdministradorNoSeEvaluaNiCuenta(t *testing.T) {
	rl := &reloj{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	srv, _ := nuevoServidorCon(t, 1<<20, func(h *Servidor) {
		h.reloj = rl.ahora
		h.usuarios = directorioFalso{lista: []string{"emp", "emp2"}}
	})
	id := subirVideo(t, srv.URL, "Seguridad", mp4Con(3))

	// el administrador puede ver y descargar el video…
	if c := peticion(t, "GET", srv.URL+"/videos/"+id, "tok-adm", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("el administrador debe poder ver el video: %d", c)
	}
	if c := peticion(t, "GET", srv.URL+"/videos/"+id+"/descargar", "tok-adm", nil, "", nil).StatusCode; c != 200 {
		t.Fatalf("el administrador debe poder descargar el video: %d", c)
	}
	// …pero no puede «completarlo»
	rl.t = rl.t.Add(10 * time.Second)
	if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-adm", nil, "", nil).StatusCode; c != 403 {
		t.Fatalf("completar como administrador: esperaba 403, obtuve %d", c)
	}
	// y no aparece en el reporte
	var rep struct {
		Resumen struct {
			Empleados  int `json:"empleados"`
			SinEmpezar int `json:"sin_empezar"`
		} `json:"resumen"`
		Empleados []struct {
			Usuario string `json:"usuario"`
		} `json:"empleados"`
		Videos []struct {
			Personas []struct{} `json:"personas"`
		} `json:"videos"`
	}
	json.NewDecoder(peticion(t, "GET", srv.URL+"/reportes/capacitacion", "tok-adm", nil, "", nil).Body).Decode(&rep)
	if rep.Resumen.Empleados != 2 || rep.Resumen.SinEmpezar != 2 || len(rep.Videos[0].Personas) != 0 {
		t.Fatalf("el administrador no debe contarse: %+v", rep)
	}
	for _, e := range rep.Empleados {
		if e.Usuario == "adm" {
			t.Fatal("el administrador aparece como empleado")
		}
	}
}

func TestReportePorEmpleadoOrdenadoPorUrgencia(t *testing.T) {
	rl := &reloj{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	srv, _ := nuevoServidorCon(t, 1<<20, func(h *Servidor) {
		h.reloj = rl.ahora
		h.usuarios = directorioFalso{lista: []string{"emp", "emp2", "emp3"}}
	})
	v1 := subirVideo(t, srv.URL, "Uno", mp4Con(3))
	v2 := subirVideo(t, srv.URL, "Dos", mp4Con(3))
	for _, id := range []string{v1, v2} { // emp completa los dos
		peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp", nil, "", nil)
	}
	peticion(t, "GET", srv.URL+"/videos/"+v1, "tok-emp2", nil, "", nil) // emp2 solo empieza uno
	rl.t = rl.t.Add(5 * time.Second)
	for _, id := range []string{v1, v2} {
		if c := peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil).StatusCode; c != 200 {
			t.Fatalf("completar: %d", c)
		}
	}

	var rep struct {
		Resumen struct {
			CompletaronTodo int `json:"completaron_todo"`
			EnProgreso      int `json:"en_progreso"`
			SinEmpezar      int `json:"sin_empezar"`
		} `json:"resumen"`
		Empleados []struct {
			Usuario     string `json:"usuario"`
			Estado      string `json:"estado"`
			Completados int    `json:"completados"`
			Total       int    `json:"total"`
			Videos      []struct {
				Estado string `json:"estado"`
			} `json:"videos"`
		} `json:"empleados"`
	}
	json.NewDecoder(peticion(t, "GET", srv.URL+"/reportes/capacitacion", "tok-adm", nil, "", nil).Body).Decode(&rep)
	if rep.Resumen.CompletaronTodo != 1 || rep.Resumen.EnProgreso != 1 || rep.Resumen.SinEmpezar != 1 {
		t.Fatalf("resumen incorrecto: %+v", rep.Resumen)
	}
	orden := []string{"emp3:pendiente", "emp2:en_progreso", "emp:completo"} // los que necesitan atención, primero
	for i, e := range rep.Empleados {
		if e.Usuario+":"+e.Estado != orden[i] {
			t.Fatalf("orden incorrecto en %d: %s:%s", i, e.Usuario, e.Estado)
		}
	}
	if rep.Empleados[2].Completados != 2 || rep.Empleados[2].Total != 2 || len(rep.Empleados[1].Videos) != 2 || rep.Empleados[1].Videos[0].Estado != "sin_empezar" || rep.Empleados[1].Videos[1].Estado != "en_progreso" {
		t.Fatalf("detalle por video incorrecto: %+v", rep.Empleados)
	}
}

func TestReporteExcel(t *testing.T) {
	rl := &reloj{t: time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)}
	srv, _ := nuevoServidorCon(t, 1<<20, func(h *Servidor) {
		h.reloj = rl.ahora
		h.usuarios = directorioFalso{lista: []string{"emp", "emp3"}}
	})
	id := subirVideo(t, srv.URL, "Seguridad", mp4Con(3))
	peticion(t, "GET", srv.URL+"/videos/"+id, "tok-emp", nil, "", nil)
	rl.t = rl.t.Add(5 * time.Second)
	peticion(t, "POST", srv.URL+"/videos/"+id+"/completar", "tok-emp", nil, "", nil)

	for tok, esperado := range map[string]int{"": 401, "tok-emp": 403} {
		if c := peticion(t, "GET", srv.URL+"/reportes/capacitacion.xlsx", tok, nil, "", nil).StatusCode; c != esperado {
			t.Fatalf("token %q: esperaba %d, obtuve %d", tok, esperado, c)
		}
	}
	resp := peticion(t, "GET", srv.URL+"/reportes/capacitacion.xlsx", "tok-adm", nil, "", nil)
	cuerpo, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "spreadsheetml.sheet") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), ".xlsx") {
		t.Fatalf("cabeceras incorrectas: %d %v", resp.StatusCode, resp.Header)
	}
	zr, err := zip.NewReader(bytes.NewReader(cuerpo), int64(len(cuerpo)))
	if err != nil {
		t.Fatalf("no es un .xlsx válido: %v", err)
	}
	partes := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		partes[f.Name] = string(b)
	}
	for _, hoja := range []string{"Resumen", "Por persona", "Detalle", "Pendientes"} {
		if !strings.Contains(partes["xl/workbook.xml"], `name="`+hoja+`"`) {
			t.Errorf("falta la hoja %q", hoja)
		}
	}
	todo := partes["xl/worksheets/sheet2.xml"] + partes["xl/worksheets/sheet4.xml"]
	if !strings.Contains(todo, "emp3") || !strings.Contains(todo, "Aún no lo ve") || !strings.Contains(partes["xl/worksheets/sheet2.xml"], "Completado el") {
		t.Error("el reporte no muestra quién completó y quién falta")
	}
}
