package servidor

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"app-go/internal/modelo"
)

const bytesPorMB = 1 << 20

// Errores que el servidor convierte en mensajes claros para el cliente.
var (
	ErrNoEncontrado = errors.New("video no encontrado")
	ErrFormato      = errors.New("el archivo no es un MP4 válido")
	ErrTamano       = errors.New("el archivo supera el tamaño máximo permitido")
	patronID        = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
)

// Listado (clase del diagrama) guarda los videos en disco y sus metadatos en videos.json.
// Es seguro para uso concurrente.
type Listado struct {
	mu              sync.RWMutex
	dir             string
	videosGuardados map[string]modelo.Video
}

// IDValido indica si el id tiene un formato aceptable (evita rutas como ../).
func IDValido(id string) bool { return patronID.MatchString(id) }

// NuevoListado carga los metadatos de dir/videos.json e importa los .mp4 que aún no estén registrados.
func NuevoListado(dir string) (*Listado, error) {
	if err := os.MkdirAll(filepath.Join(dir, "videos"), 0o750); err != nil {
		return nil, err
	}
	l := &Listado{dir: dir, videosGuardados: map[string]modelo.Video{}}
	b, err := os.ReadFile(l.rutaMeta())
	switch {
	case err == nil:
		var lista []modelo.Video
		if err := json.Unmarshal(b, &lista); err != nil {
			return nil, err
		}
		for _, v := range lista {
			l.videosGuardados[v.ID] = v
		}
	case !os.IsNotExist(err):
		return nil, err
	}
	archivos, err := filepath.Glob(filepath.Join(dir, "videos", "*.mp4"))
	if err != nil {
		return nil, err
	}
	cambio := false
	for _, ruta := range archivos {
		id := strings.TrimSuffix(filepath.Base(ruta), ".mp4")
		if _, ok := l.videosGuardados[id]; ok || !IDValido(id) {
			continue
		}
		info, err := os.Stat(ruta)
		if err != nil {
			continue
		}
		l.videosGuardados[id] = modelo.Video{ID: id, Titulo: id, Categoria: "general", PesoMB: float64(info.Size()) / bytesPorMB,
			Duracion: duracionMP4(ruta), SubidoPor: "sistema", Fecha: info.ModTime()}
		cambio = true
	}
	for id, v := range l.videosGuardados { // completa datos que no existían cuando se registró el video
		if v.Duracion > 0 && v.PesoMB > 0 {
			continue
		}
		if v.Duracion == 0 {
			v.Duracion = duracionMP4(l.Ruta(id))
		}
		if info, err := os.Stat(l.Ruta(id)); v.PesoMB == 0 && err == nil {
			v.PesoMB = float64(info.Size()) / bytesPorMB
		}
		l.videosGuardados[id] = v
		cambio = true
	}
	if cambio {
		if err := l.guardar(); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *Listado) rutaMeta() string { return filepath.Join(l.dir, "videos.json") }

// Ruta devuelve la ruta en disco del video (el id debe haberse validado antes).
func (l *Listado) Ruta(id string) string { return filepath.Join(l.dir, "videos", id+".mp4") }

// guardar escribe los metadatos de forma atómica. Requiere el candado de escritura.
func (l *Listado) guardar() error {
	lista := make([]modelo.Video, 0, len(l.videosGuardados))
	for _, v := range l.videosGuardados {
		lista = append(lista, v)
	}
	sort.Slice(lista, func(i, j int) bool { return lista[i].Fecha.Before(lista[j].Fecha) })
	b, err := json.MarshalIndent(lista, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.rutaMeta() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, l.rutaMeta())
}

func nuevoID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "v-" + hex.EncodeToString(b), nil
}

// AgregarVideo valida que el contenido sea un MP4 (firma "ftyp"), lo guarda y registra sus metadatos.
func (l *Listado) AgregarVideo(v modelo.Video, src io.Reader, maxBytes int64) (modelo.Video, error) {
	cabecera := make([]byte, 12)
	if _, err := io.ReadFull(src, cabecera); err != nil || !bytes.Equal(cabecera[4:8], []byte("ftyp")) {
		return modelo.Video{}, ErrFormato
	}
	id, err := nuevoID()
	if err != nil {
		return modelo.Video{}, err
	}
	v.ID, v.Fecha = id, time.Now()

	tmp, err := os.CreateTemp(filepath.Join(l.dir, "videos"), "subida-*.tmp")
	if err != nil {
		return modelo.Video{}, err
	}
	defer os.Remove(tmp.Name()) // si ya se renombró, no hay nada que borrar
	escrito, err := tmp.Write(cabecera)
	var total int64
	if err == nil {
		var n int64
		n, err = io.Copy(tmp, io.LimitReader(src, maxBytes-int64(escrito)+1))
		total = int64(escrito) + n
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return modelo.Video{}, err
	}
	if total > maxBytes {
		return modelo.Video{}, ErrTamano
	}
	if err := os.Rename(tmp.Name(), l.Ruta(id)); err != nil {
		return modelo.Video{}, err
	}
	v.PesoMB = float64(total) / bytesPorMB
	v.Duracion = duracionMP4(l.Ruta(id))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.videosGuardados[id] = v
	if err := l.guardar(); err != nil {
		delete(l.videosGuardados, id)
		if rerr := os.Remove(l.Ruta(id)); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return modelo.Video{}, err
	}
	return v, nil
}

// Listar devuelve los videos (más recientes primero), opcionalmente filtrados por categoría.
func (l *Listado) Listar(categoria string) []modelo.Video {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := []modelo.Video{}
	for _, v := range l.videosGuardados {
		if categoria == "" || strings.EqualFold(v.Categoria, categoria) {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fecha.After(out[j].Fecha) })
	return out
}

// BuscarVideo devuelve los metadatos de un video, o ErrNoEncontrado.
func (l *Listado) BuscarVideo(id string) (modelo.Video, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	v, ok := l.videosGuardados[id]
	if !ok {
		return modelo.Video{}, ErrNoEncontrado
	}
	return v, nil
}

// Eliminar borra el archivo y sus metadatos.
func (l *Listado) Eliminar(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.videosGuardados[id]
	if !ok {
		return ErrNoEncontrado
	}
	delete(l.videosGuardados, id)
	if err := l.guardar(); err != nil {
		l.videosGuardados[id] = v
		return err
	}
	if err := os.Remove(l.Ruta(id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
