package servidor

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"app-go/internal/auth"
	"app-go/internal/modelo"
	"app-go/internal/progreso"
)

const rolAdmin = "administrador"

// videoVista agrega al video el avance del usuario que consulta.
type videoVista struct {
	modelo.Video
	Completado   bool       `json:"completado"`
	CompletadoEn *time.Time `json:"completado_en,omitempty"`
}

func vista(v modelo.Video, est map[string]progreso.Registro) videoVista {
	r := est[v.ID]
	return videoVista{Video: v, Completado: r.Completado, CompletadoEn: r.CompletadoEn}
}

// json responde con el valor en formato JSON.
func (sv *Servidor) json(w http.ResponseWriter, codigo int, v interface{}) {
	auth.EscribirJSON(w, codigo, v)
}

// exigirAdmin devuelve false (y responde 403) si la sesión no es de administrador.
func (sv *Servidor) exigirAdmin(w http.ResponseWriter, r *http.Request, s *auth.Sesion) bool {
	if s.Rol == rolAdmin {
		return true
	}
	sv.registro.Registrar("ACCESO_DENEGADO", "motivo=rol_insuficiente", "usuario="+s.Usuario, "rol="+s.Rol, "ruta="+r.URL.Path)
	auth.Responder(w, http.StatusForbidden, "Permiso insuficiente")
	return false
}

// /videos: GET lista, POST sube (solo administrador).
func (sv *Servidor) coleccion(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	switch r.Method {
	case http.MethodGet:
		est := sv.avance.Estado(s.Usuario)
		lista := []videoVista{}
		for _, v := range sv.baseDeVideos.Listar(r.URL.Query().Get("categoria")) {
			lista = append(lista, vista(v, est))
		}
		sv.registro.Registrar("VIDEO_LISTADO", "usuario="+s.Usuario, "rol="+s.Rol, "resultado=200")
		sv.json(w, http.StatusOK, lista)
	case http.MethodPost:
		sv.subir(w, r, s)
	default:
		auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
	}
}

func (sv *Servidor) subir(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	if !sv.exigirAdmin(w, r, s) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, sv.maxBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		sv.registro.Registrar("VIDEO_SUBIDA_RECHAZADA", "usuario="+s.Usuario, "motivo=formulario_invalido")
		auth.Responder(w, http.StatusBadRequest, "Formulario multipart inválido o demasiado grande")
		return
	}
	defer r.MultipartForm.RemoveAll()

	titulo := strings.TrimSpace(r.FormValue("titulo"))
	categoria := strings.TrimSpace(r.FormValue("categoria"))
	descripcion := strings.TrimSpace(r.FormValue("descripcion"))
	if categoria == "" {
		categoria = "general"
	}
	if titulo == "" || utf8.RuneCountInString(titulo) > 100 ||
		utf8.RuneCountInString(categoria) > 40 || utf8.RuneCountInString(descripcion) > 500 {
		sv.registro.Registrar("VIDEO_SUBIDA_RECHAZADA", "usuario="+s.Usuario, "motivo=metadatos_invalidos")
		auth.Responder(w, http.StatusBadRequest, "Título obligatorio (máx. 100), categoría (máx. 40) y descripción (máx. 500)")
		return
	}
	f, _, err := r.FormFile("archivo")
	if err != nil {
		sv.registro.Registrar("VIDEO_SUBIDA_RECHAZADA", "usuario="+s.Usuario, "motivo=sin_archivo")
		auth.Responder(w, http.StatusBadRequest, "Falta el campo «archivo»")
		return
	}
	defer f.Close()

	v, err := sv.baseDeVideos.AgregarVideo(modelo.Video{Titulo: titulo, Categoria: categoria, Descripcion: descripcion, SubidoPor: s.Usuario}, f, sv.maxBytes)
	switch {
	case errors.Is(err, ErrFormato):
		sv.registro.Registrar("VIDEO_SUBIDA_RECHAZADA", "usuario="+s.Usuario, "motivo=no_es_mp4")
		auth.Responder(w, http.StatusBadRequest, "El archivo no es un MP4 válido")
	case errors.Is(err, ErrTamano):
		sv.registro.Registrar("VIDEO_SUBIDA_RECHAZADA", "usuario="+s.Usuario, "motivo=tamano")
		auth.Responder(w, http.StatusRequestEntityTooLarge, "El archivo supera el tamaño máximo")
	case err != nil:
		sv.registro.Registrar("ERROR_INTERNO", "operacion=subida", "usuario="+s.Usuario)
		auth.Responder(w, http.StatusInternalServerError, "Error interno")
	default:
		sv.registro.Registrar("VIDEO_SUBIDA", "usuario="+s.Usuario, "rol="+s.Rol, "video="+v.ID, "resultado=201")
		sv.json(w, http.StatusCreated, v)
	}
}

// /videos/{id}, /videos/{id}/info, /videos/{id}/descargar
func (sv *Servidor) elemento(w http.ResponseWriter, r *http.Request, s *auth.Sesion) {
	partes := strings.Split(strings.TrimPrefix(r.URL.Path, "/videos/"), "/")
	id, sub := partes[0], ""
	if len(partes) > 2 {
		auth.Responder(w, http.StatusNotFound, "Ruta no encontrada")
		return
	}
	if len(partes) == 2 {
		sub = partes[1]
	}
	if !IDValido(id) {
		sv.registro.Registrar("VIDEO_NO_ENCONTRADO", "usuario="+s.Usuario, "rol="+s.Rol, "video=invalido")
		auth.Responder(w, http.StatusNotFound, "Video no encontrado")
		return
	}

	if sub == "completar" {
		if r.Method != http.MethodPost {
			auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
			return
		}
		sv.completar(w, s, id)
		return
	}
	if r.Method == http.MethodDelete && sub == "" {
		sv.eliminar(w, r, s, id)
		return
	}
	if r.Method != http.MethodGet {
		auth.Responder(w, http.StatusMethodNotAllowed, "Método no permitido")
		return
	}
	v, err := sv.baseDeVideos.BuscarVideo(id)
	if err != nil {
		sv.registro.Registrar("VIDEO_NO_ENCONTRADO", "usuario="+s.Usuario, "rol="+s.Rol, "video="+id)
		auth.Responder(w, http.StatusNotFound, "Video no encontrado")
		return
	}
	switch sub {
	case "info":
		sv.json(w, http.StatusOK, vista(v, sv.avance.Estado(s.Usuario)))
	case "", "descargar":
		if sub == "" && s.Rol != rolAdmin { // ver en pantalla: empieza la visualización (los administradores no se evalúan)
			if err := sv.avance.RegistrarVista(s.Usuario, v.ID, sv.ahora()); err != nil {
				sv.registro.Registrar("ERROR_INTERNO", "operacion=registrar_vista", "video="+v.ID)
			}
		}
		sv.entregar(w, r, s, v, sub == "descargar")
	default:
		auth.Responder(w, http.StatusNotFound, "Ruta no encontrada")
	}
}

func (sv *Servidor) entregar(w http.ResponseWriter, r *http.Request, s *auth.Sesion, v modelo.Video, descarga bool) {
	f, err := os.Open(sv.baseDeVideos.Ruta(v.ID))
	if err != nil {
		sv.registro.Registrar("VIDEO_NO_ENCONTRADO", "usuario="+s.Usuario, "rol="+s.Rol, "video="+v.ID)
		auth.Responder(w, http.StatusNotFound, "Video no encontrado")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		sv.registro.Registrar("ERROR_INTERNO", "operacion=leer_video", "video="+v.ID)
		auth.Responder(w, http.StatusInternalServerError, "Error interno")
		return
	}
	evento := "VIDEO_CONSULTA"
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if descarga {
		evento = "VIDEO_DESCARGA"
		w.Header().Set("Content-Disposition", `attachment; filename="`+v.ID+`.mp4"`)
	}
	sv.registro.Registrar(evento, "usuario="+s.Usuario, "rol="+s.Rol, "video="+v.ID, "resultado=200")
	http.ServeContent(w, r, v.ID+".mp4", info.ModTime(), f)
}

func (sv *Servidor) eliminar(w http.ResponseWriter, r *http.Request, s *auth.Sesion, id string) {
	if !sv.exigirAdmin(w, r, s) {
		return
	}
	if err := sv.baseDeVideos.Eliminar(id); err != nil {
		if errors.Is(err, ErrNoEncontrado) {
			auth.Responder(w, http.StatusNotFound, "Video no encontrado")
			return
		}
		sv.registro.Registrar("ERROR_INTERNO", "operacion=eliminar", "video="+id)
		auth.Responder(w, http.StatusInternalServerError, "Error interno")
		return
	}
	sv.registro.Registrar("VIDEO_ELIMINADO", "usuario="+s.Usuario, "rol="+s.Rol, "video="+id, "resultado=200")
	auth.Responder(w, http.StatusOK, "Video eliminado")
}

// /media/...: los archivos nunca se sirven por enlace directo.
func (sv *Servidor) enlaceDirecto(w http.ResponseWriter, r *http.Request) {
	sv.registro.Registrar("ACCESO_DENEGADO", "motivo=enlace_directo", "ruta="+r.URL.Path)
	auth.Responder(w, http.StatusForbidden, "Acceso directo no permitido")
}

// completar marca la capacitación como completada para quien llama (solo empleados).
func (sv *Servidor) completar(w http.ResponseWriter, s *auth.Sesion, id string) {
	if s.Rol == rolAdmin { // quien sube las capacitaciones no se capacita
		sv.registro.Registrar("VIDEO_COMPLETAR_RECHAZADO", "usuario="+s.Usuario, "video="+id, "motivo=administrador")
		auth.Responder(w, http.StatusForbidden, "Los administradores no realizan capacitaciones")
		return
	}
	v, err := sv.baseDeVideos.BuscarVideo(id)
	if err != nil {
		auth.Responder(w, http.StatusNotFound, "Video no encontrado")
		return
	}
	reg, err := sv.avance.Completar(s.Usuario, id, v.Duracion, sv.ahora())
	switch {
	case errors.Is(err, progreso.ErrSinInicio):
		sv.registro.Registrar("VIDEO_COMPLETAR_RECHAZADO", "usuario="+s.Usuario, "video="+id, "motivo=sin_inicio")
		auth.Responder(w, http.StatusBadRequest, "Primero debe ver el video")
	case errors.Is(err, progreso.ErrIncompleto):
		sv.registro.Registrar("VIDEO_COMPLETAR_RECHAZADO", "usuario="+s.Usuario, "video="+id, "motivo=tiempo_insuficiente")
		auth.Responder(w, http.StatusBadRequest, "Aún no se ha visto el video completo")
	case err != nil:
		sv.registro.Registrar("ERROR_INTERNO", "operacion=completar", "video="+id)
		auth.Responder(w, http.StatusInternalServerError, "Error interno")
	default:
		sv.registro.Registrar("VIDEO_COMPLETADO", "usuario="+s.Usuario, "rol="+s.Rol, "video="+id, "resultado=200")
		sv.json(w, http.StatusOK, map[string]interface{}{"completado": true, "completado_en": reg.CompletadoEn})
	}
}
