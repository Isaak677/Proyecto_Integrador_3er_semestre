package servidor

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"time"

	"app-go/internal/auth"
	"app-go/internal/xlsx"
)

const formatoFecha = "02/01/2006 15:04"

func local(t *time.Time) string { return t.In(time.Local).Format(formatoFecha) }

// hojaB ayuda a armar una hoja fila por fila.
type hojaB struct{ h xlsx.Hoja }

func nuevaHoja(nombre string, anchos ...float64) *hojaB {
	return &hojaB{h: xlsx.Hoja{Nombre: nombre, Anchos: anchos, Altos: map[int]float64{}}}
}

func (b *hojaB) fila(c ...xlsx.Celda) int {
	b.h.Filas = append(b.h.Filas, c)
	return len(b.h.Filas)
}

// ancha agrega una fila de una sola celda combinada a lo ancho (títulos, notas y avisos).
func (b *hojaB) ancha(texto string, e xlsx.Estilo, alto float64) {
	n := b.fila(xlsx.Celda{V: texto, E: e})
	b.h.Combinar = append(b.h.Combinar, fmt.Sprintf("A%d:%s%d", n, colLetra(len(b.h.Anchos)-1), n))
	if alto > 0 {
		b.h.Altos[n] = alto
	}
}

func colLetra(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func txt(v interface{}, e xlsx.Estilo) xlsx.Celda { return xlsx.Celda{V: v, E: e} }

func encabezados(b *hojaB, nombres ...string) {
	cs := make([]xlsx.Celda, len(nombres))
	for i, n := range nombres {
		cs[i] = txt(n, xlsx.Encabezado)
	}
	b.h.FilaEncabezado = b.fila(cs...)
	b.h.Altos[b.h.FilaEncabezado] = 32
}

// estadoVideo devuelve el texto y el color con que se muestra la situación de un video.
func estadoVideo(a avanceVideo) (string, xlsx.Estilo) {
	switch a.Estado {
	case estCompletado:
		return "Completado el " + local(a.CompletadoEn), xlsx.Completado
	case estEnProgreso:
		return "En progreso (empezó el " + local(a.PrimerInicio) + ")", xlsx.EnProgreso
	}
	return "Pendiente: aún no lo ve", xlsx.Pendiente
}

func estadoEmpleado(e empleadoReporte) (string, xlsx.Estilo) {
	switch e.Estado {
	case empCompleto:
		return "Completó todo", xlsx.Completado
	case empEnProgreso:
		return "En progreso", xlsx.EnProgreso
	}
	return "Pendiente", xlsx.Pendiente
}

func porcentaje(parte, total int) interface{} {
	if total == 0 {
		return "—"
	}
	return float64(parte) / float64(total)
}

func hojasReporte(rep reporte) []xlsx.Hoja {
	const aviso = "Solo se incluye a los empleados: los administradores suben las capacitaciones y no se evalúan."
	sinLista := rep.EmpleadosRegistrados == nil
	nota := "No se pudo consultar la lista de empleados: solo aparecen quienes ya vieron algún video."

	// ---- Resumen
	r := nuevaHoja("Resumen", 38, 18, 13, 14, 14, 14, 16)
	r.h.SinCuadricula, r.h.Apaisada = true, true
	r.ancha("Reporte de capacitación", xlsx.Titulo, 32)
	r.ancha("Generado el "+local(&rep.Generado)+". "+aviso, xlsx.Subtitulo, 34)
	r.fila()
	var empleados interface{} = rep.Resumen.Empleados
	if sinLista {
		empleados = "No disponible"
	}
	r.fila(txt("Empleados registrados", xlsx.Etiqueta), txt(empleados, xlsx.TextoCentro))
	r.fila(txt("Videos publicados", xlsx.Etiqueta), txt(rep.Resumen.Videos, xlsx.Numero))
	r.fila(txt("Empleados que completaron todo", xlsx.Etiqueta), txt(rep.Resumen.CompletaronTodo, xlsx.Numero))
	r.fila(txt("Empleados en progreso", xlsx.Etiqueta), txt(rep.Resumen.EnProgreso, xlsx.Numero))
	r.fila(txt("Empleados que aún no empiezan", xlsx.Etiqueta), txt(rep.Resumen.SinEmpezar, xlsx.Numero))
	if sinLista {
		r.ancha(nota, xlsx.Subtitulo, 20)
	}
	r.fila()
	r.ancha("Resultados por video", xlsx.Seccion, 24)
	encabezados(r, "Video", "Categoría", "Duración", "Completaron", "En progreso", "Aún no lo ven", "% que completó")
	r.h.FilaEncabezado = 0 // sin filtro ni fijación en esta hoja
	for _, v := range rep.Videos {
		var dur, sin interface{} = "—", "—"
		if v.Duracion > 0 {
			dur = time.Duration(v.Duracion * float64(time.Second))
		}
		total := v.Completaron + v.EnProgreso
		if v.SinEmpezar != nil {
			sin = len(v.SinEmpezar)
			total += len(v.SinEmpezar)
		}
		durEstilo := xlsx.Duracion
		if _, esTexto := dur.(string); esTexto {
			durEstilo = xlsx.TextoCentro
		}
		sinEstilo := xlsx.Numero
		if _, esTexto := sin.(string); esTexto {
			sinEstilo = xlsx.TextoCentro
		}
		pct := porcentaje(v.Completaron, total)
		pctEstilo := xlsx.Porcentaje
		if _, esTexto := pct.(string); esTexto {
			pctEstilo = xlsx.TextoCentro
		}
		r.fila(txt(v.Titulo, xlsx.Texto), txt(v.Categoria, xlsx.TextoCentro), txt(dur, durEstilo),
			txt(v.Completaron, xlsx.Numero), txt(v.EnProgreso, xlsx.Numero), txt(sin, sinEstilo), txt(pct, pctEstilo))
	}
	if len(rep.Videos) == 0 {
		r.ancha("Todavía no hay videos publicados.", xlsx.Subtitulo, 20)
	}

	// ---- Por persona: una fila por empleado y una columna por video
	anchos := []float64{24, 17, 14, 12}
	for range rep.Videos {
		anchos = append(anchos, 32)
	}
	p := nuevaHoja("Por persona", anchos...)
	p.h.Apaisada, p.h.ColumnasFijas = true, 1
	p.ancha("Avance por empleado", xlsx.Titulo, 32)
	p.ancha("Cada columna de video indica si el empleado lo completó, lo empezó o aún no lo ve. Los pendientes aparecen primero. "+aviso, xlsx.Subtitulo, 34)
	p.fila()
	cab := []string{"Empleado", "Estado general", "Completados", "% de avance"}
	for _, v := range rep.Videos {
		cab = append(cab, v.Titulo)
	}
	encabezados(p, cab...)
	for _, e := range rep.Empleados {
		estado, estilo := estadoEmpleado(e)
		fila := []xlsx.Celda{txt(e.Usuario, xlsx.Etiqueta), txt(estado, estilo), txt(fmt.Sprintf("%d de %d", e.Completados, e.Total), xlsx.TextoCentro)}
		pct := porcentaje(e.Completados, e.Total)
		if _, esTexto := pct.(string); esTexto {
			fila = append(fila, txt(pct, xlsx.TextoCentro))
		} else {
			fila = append(fila, txt(pct, xlsx.Porcentaje))
		}
		for _, a := range e.Videos {
			t, st := estadoVideo(a)
			fila = append(fila, txt(t, st))
		}
		p.fila(fila...)
	}
	if len(rep.Empleados) == 0 {
		p.ancha("No hay empleados para mostrar todavía.", xlsx.Subtitulo, 20)
	}

	// ---- Detalle: una fila por empleado y video, con fechas (sirve para filtrar y analizar)
	d := nuevaHoja("Detalle", 24, 34, 16, 20, 18, 18, 18, 16)
	d.h.Apaisada = true
	d.ancha("Detalle por empleado y video", xlsx.Titulo, 32)
	d.ancha("Use las flechas del encabezado para filtrar por empleado, video o estado. "+aviso, xlsx.Subtitulo, 34)
	d.fila()
	encabezados(d, "Empleado", "Video", "Categoría", "Estado", "Primer inicio", "Completado el", "Tiempo hasta completar", "Duración del video")
	datosVideo := map[string]videoReporte{}
	for _, v := range rep.Videos {
		datosVideo[v.ID] = v
	}
	for _, e := range rep.Empleados {
		for _, a := range e.Videos {
			v := datosVideo[a.ID]
			var estado string
			var estilo xlsx.Estilo
			switch a.Estado {
			case estCompletado:
				estado, estilo = "Completado", xlsx.Completado
			case estEnProgreso:
				estado, estilo = "En progreso", xlsx.EnProgreso
			default:
				estado, estilo = "Pendiente", xlsx.Pendiente
			}
			var inicio, fin, tardo, dur interface{}
			if a.PrimerInicio != nil {
				inicio = *a.PrimerInicio
			}
			if a.CompletadoEn != nil {
				fin = *a.CompletadoEn
				tardo = a.CompletadoEn.Sub(*a.PrimerInicio)
			}
			if v.Duracion > 0 {
				dur = time.Duration(v.Duracion * float64(time.Second))
			}
			d.fila(txt(e.Usuario, xlsx.Texto), txt(a.Titulo, xlsx.Texto), txt(v.Categoria, xlsx.TextoCentro), txt(estado, estilo),
				txt(inicio, xlsx.FechaHora), txt(fin, xlsx.FechaHora), txt(tardo, xlsx.Duracion), txt(dur, xlsx.Duracion))
		}
	}

	// ---- Pendientes: la lista corta para dar seguimiento
	q := nuevaHoja("Pendientes", 24, 34, 30, 20)
	q.ancha("Capacitaciones pendientes", xlsx.Titulo, 32)
	q.ancha("Empleados que todavía deben completar un video. "+aviso, xlsx.Subtitulo, 34)
	q.fila()
	encabezados(q, "Empleado", "Video", "Situación", "Empezó el")
	hay := false
	for _, e := range rep.Empleados {
		for _, a := range e.Videos {
			switch a.Estado {
			case estEnProgreso:
				q.fila(txt(e.Usuario, xlsx.Texto), txt(a.Titulo, xlsx.Texto), txt("Lo empezó y no lo terminó", xlsx.EnProgreso), txt(*a.PrimerInicio, xlsx.FechaHora))
				hay = true
			case estSinEmpezar:
				q.fila(txt(e.Usuario, xlsx.Texto), txt(a.Titulo, xlsx.Texto), txt("Aún no lo ve", xlsx.Pendiente), txt(nil, xlsx.FechaHora))
				hay = true
			}
		}
	}
	if !hay {
		q.ancha("¡Todos los empleados completaron todos los videos!", xlsx.Completado, 26)
		q.h.FilaEncabezado = 4
	}
	return []xlsx.Hoja{r.h, p.h, d.h, q.h}
}

// reporteXLSX entrega el informe como libro de Excel con formato.
func (sv *Servidor) reporteXLSX(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	rep, ok := sv.pedirReporte(w, r, s, "xlsx")
	if !ok {
		return
	}
	var buf bytes.Buffer
	if err := xlsx.Escribir(&buf, hojasReporte(rep)); err != nil {
		sv.registro.Registrar("ERROR_INTERNO", "operacion=reporte_xlsx")
		auth.Responder(w, http.StatusInternalServerError, "No se pudo generar el reporte")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="reporte-capacitacion-`+rep.Generado.In(time.Local).Format("2006-01-02")+`.xlsx"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(buf.Bytes()); err != nil {
		log.Printf("no se pudo enviar el reporte: %v", err)
	}
}
