package servidor

import (
	"encoding/csv"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"app-go/internal/auth"
	"app-go/internal/progreso"
)

// Directorio entrega la lista de empleados registrados (la tiene el servicio de autenticación).
type Directorio interface {
	Empleados(token string) ([]string, error)
}

// Estados de una persona en un video y en el conjunto de capacitaciones.
const (
	estCompletado = "completado"
	estEnProgreso = "en_progreso"
	estSinEmpezar = "sin_empezar"
	empCompleto   = "completo"
	empEnProgreso = "en_progreso"
	empPendiente  = "pendiente"
)

// personaReporte: una persona que ya empezó un video concreto.
type personaReporte struct {
	Usuario      string     `json:"usuario"`
	Estado       string     `json:"estado"` // "completado" o "en_progreso"
	PrimerInicio time.Time  `json:"primer_inicio"`
	CompletadoEn *time.Time `json:"completado_en,omitempty"`
}

// videoReporte: resultados de un video.
type videoReporte struct {
	ID          string           `json:"id"`
	Titulo      string           `json:"titulo"`
	Categoria   string           `json:"categoria"`
	Duracion    float64          `json:"duracion_seg"`
	Completaron int              `json:"completaron"`
	EnProgreso  int              `json:"en_progreso"`
	Personas    []personaReporte `json:"personas"`
	SinEmpezar  []string         `json:"sin_empezar"` // null si no se pudo consultar la lista de empleados
}

// avanceVideo: situación de un empleado en un video (incluye «sin empezar»).
type avanceVideo struct {
	ID           string     `json:"id"`
	Titulo       string     `json:"titulo"`
	Estado       string     `json:"estado"`
	PrimerInicio *time.Time `json:"primer_inicio,omitempty"`
	CompletadoEn *time.Time `json:"completado_en,omitempty"`
}

// empleadoReporte: situación de un empleado en todas las capacitaciones.
type empleadoReporte struct {
	Usuario     string        `json:"usuario"`
	Estado      string        `json:"estado"` // completo, en_progreso o pendiente
	Completados int           `json:"completados"`
	Total       int           `json:"total"`
	Videos      []avanceVideo `json:"videos"`
}

type resumen struct {
	Empleados       int `json:"empleados"`
	Videos          int `json:"videos"`
	CompletaronTodo int `json:"completaron_todo"`
	EnProgreso      int `json:"en_progreso"`
	SinEmpezar      int `json:"sin_empezar"`
}

type reporte struct {
	Generado             time.Time         `json:"generado"`
	EmpleadosRegistrados *int              `json:"empleados_registrados"` // null si no se pudo consultar
	Resumen              resumen           `json:"resumen"`
	Empleados            []empleadoReporte `json:"empleados"`
	Videos               []videoReporte    `json:"videos"`
}

// construir arma el reporte. Solo cuentan los empleados: los administradores suben las
// capacitaciones y no se evalúan. El token es el del administrador que pide el reporte.
func (sv *Servidor) construir(token string) reporte {
	out := reporte{Generado: sv.ahora(), Videos: []videoReporte{}, Empleados: []empleadoReporte{}}

	conocidos := map[string]bool{}
	var nombres []string
	if sv.usuarios != nil {
		if lista, err := sv.usuarios.Empleados(token); err == nil {
			n := len(lista)
			out.EmpleadosRegistrados = &n
			for _, e := range lista {
				conocidos[e] = true
				nombres = append(nombres, e)
			}
		}
	}
	conLista := out.EmpleadosRegistrados != nil

	registros := map[string]map[string]progreso.Registro{} // usuario → video → avance
	for _, r := range sv.avance.Todos() {
		if conLista && !conocidos[r.Usuario] {
			continue
		}
		if registros[r.Usuario] == nil {
			registros[r.Usuario] = map[string]progreso.Registro{}
		}
		registros[r.Usuario][r.VideoID] = r
	}
	if !conLista { // sin la lista oficial solo se conoce a quienes ya vieron algo
		for u := range registros {
			nombres = append(nombres, u)
		}
	}
	sort.Strings(nombres)

	videos := sv.baseDeVideos.Listar("")
	out.Resumen.Videos = len(videos)
	out.Resumen.Empleados = len(nombres)

	for _, v := range videos {
		vr := videoReporte{ID: v.ID, Titulo: v.Titulo, Categoria: v.Categoria, Duracion: v.Duracion, Personas: []personaReporte{}}
		if conLista {
			vr.SinEmpezar = []string{}
		}
		for _, u := range nombres {
			r, vio := registros[u][v.ID]
			switch {
			case !vio:
				if conLista {
					vr.SinEmpezar = append(vr.SinEmpezar, u)
				}
			case r.Completado:
				vr.Completaron++
				vr.Personas = append(vr.Personas, personaReporte{Usuario: u, Estado: estCompletado, PrimerInicio: r.PrimerInicio, CompletadoEn: r.CompletadoEn})
			default:
				vr.EnProgreso++
				vr.Personas = append(vr.Personas, personaReporte{Usuario: u, Estado: estEnProgreso, PrimerInicio: r.PrimerInicio})
			}
		}
		out.Videos = append(out.Videos, vr)
	}

	for _, u := range nombres {
		e := empleadoReporte{Usuario: u, Total: len(videos), Videos: []avanceVideo{}}
		empezados := 0
		for _, v := range videos {
			a := avanceVideo{ID: v.ID, Titulo: v.Titulo, Estado: estSinEmpezar}
			if r, vio := registros[u][v.ID]; vio {
				inicio := r.PrimerInicio
				a.PrimerInicio, empezados = &inicio, empezados+1
				a.Estado = estEnProgreso
				if r.Completado {
					a.Estado, a.CompletadoEn = estCompletado, r.CompletadoEn
					e.Completados++
				}
			}
			e.Videos = append(e.Videos, a)
		}
		switch {
		case e.Total > 0 && e.Completados == e.Total:
			e.Estado = empCompleto
			out.Resumen.CompletaronTodo++
		case empezados > 0:
			e.Estado = empEnProgreso
			out.Resumen.EnProgreso++
		default:
			e.Estado = empPendiente
			out.Resumen.SinEmpezar++
		}
		out.Empleados = append(out.Empleados, e)
	}
	// Quienes más atención necesitan van primero: pendientes, luego en progreso, luego completos.
	orden := map[string]int{empPendiente: 0, empEnProgreso: 1, empCompleto: 2}
	sort.SliceStable(out.Empleados, func(i, j int) bool { return orden[out.Empleados[i].Estado] < orden[out.Empleados[j].Estado] })
	return out
}

// pedirReporte comprueba método y permisos y devuelve el reporte; ok=false si ya respondió.
func (sv *Servidor) pedirReporte(w http.ResponseWriter, r *http.Request, s *auth.Sesion, formato string) (reporte, bool) {
	if r.Method != http.MethodGet {
		auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
		return reporte{}, false
	}
	if !sv.exigirAdmin(w, r, s) {
		return reporte{}, false
	}
	sv.registro.Registrar("REPORTE_CONSULTADO", "usuario="+s.Usuario, "formato="+formato)
	return sv.construir(auth.ExtraerToken(r)), true
}

func (sv *Servidor) reporteJSON(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	if rep, ok := sv.pedirReporte(w, r, s, "json"); ok {
		sv.json(w, http.StatusOK, rep)
	}
}

// celda evita que Excel interprete como fórmula un texto que empiece con = + - @.
func celda(t string) string {
	if t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + t
	}
	return t
}

// reporteCSV entrega los datos sin formato (una fila por empleado y video), útil para el análisis estadístico.
func (sv *Servidor) reporteCSV(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	rep, ok := sv.pedirReporte(w, r, s, "csv")
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="reporte-capacitacion.csv"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write([]byte("\xEF\xBB\xBF")); err != nil { // marca UTF-8 para que Excel muestre bien las tildes
		log.Printf("no se pudo enviar el CSV: %v", err)
		return
	}
	filas := [][]string{{"video_id", "titulo", "usuario", "estado", "primer_inicio", "completado_en"}}
	for _, v := range rep.Videos {
		for _, p := range v.Personas {
			fin := ""
			if p.CompletadoEn != nil {
				fin = p.CompletadoEn.UTC().Format(time.RFC3339)
			}
			filas = append(filas, []string{v.ID, celda(v.Titulo), celda(p.Usuario), p.Estado, p.PrimerInicio.UTC().Format(time.RFC3339), fin})
		}
		for _, u := range v.SinEmpezar {
			filas = append(filas, []string{v.ID, celda(v.Titulo), celda(u), estSinEmpezar, "", ""})
		}
	}
	if err := csv.NewWriter(w).WriteAll(filas); err != nil {
		log.Printf("no se pudo enviar el CSV: %v", err)
	}
}
