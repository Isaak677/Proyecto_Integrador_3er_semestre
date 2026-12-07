// Package progreso registra qué usuarios vieron y completaron cada video de capacitación.
// Los datos se guardan en datos/progreso.json.
package progreso

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// UmbralVisto: fracción de la duración que debe haber transcurrido desde que se empezó a ver el video.
	UmbralVisto = 0.9
	// VentanaSesion: si pasa más tiempo sin pedir el video, se considera una visualización nueva.
	VentanaSesion = 30 * time.Minute
)

var (
	ErrSinInicio  = errors.New("el usuario no ha empezado a ver el video")
	ErrIncompleto = errors.New("aún no transcurrió el tiempo del video")
)

// Registro es el avance de un usuario en un video.
type Registro struct {
	Usuario        string     `json:"usuario"`
	VideoID        string     `json:"video_id"`
	PrimerInicio   time.Time  `json:"primer_inicio"`
	InicioSesion   time.Time  `json:"inicio_sesion"`
	UltimaPeticion time.Time  `json:"ultima_peticion"`
	Completado     bool       `json:"completado"`
	CompletadoEn   *time.Time `json:"completado_en,omitempty"`
}

type par struct{ usuario, video string }

// Store es seguro para uso concurrente.
type Store struct {
	mu   sync.Mutex
	ruta string
	regs map[par]*Registro
}

// Abrir carga dir/progreso.json (si existe).
func Abrir(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	s := &Store{ruta: filepath.Join(dir, "progreso.json"), regs: map[par]*Registro{}}
	b, err := os.ReadFile(s.ruta)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var lista []Registro
	if err := json.Unmarshal(b, &lista); err != nil {
		return nil, err
	}
	for i := range lista {
		r := lista[i]
		s.regs[par{r.Usuario, r.VideoID}] = &r
	}
	return s, nil
}

// guardar escribe de forma atómica. Requiere el candado.
func (s *Store) guardar() error {
	lista := make([]Registro, 0, len(s.regs))
	for _, r := range s.regs {
		lista = append(lista, *r)
	}
	sort.Slice(lista, func(i, j int) bool { return lista[i].PrimerInicio.Before(lista[j].PrimerInicio) })
	b, err := json.MarshalIndent(lista, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.ruta + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, s.ruta)
}

// RegistrarVista anota que el usuario pidió el video para verlo. El navegador hace varias
// peticiones por visualización, por eso solo se abre una visualización nueva tras una pausa larga.
func (s *Store) RegistrarVista(usuario, video string, ahora time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := par{usuario, video}
	r, ok := s.regs[k]
	if !ok {
		s.regs[k] = &Registro{Usuario: usuario, VideoID: video, PrimerInicio: ahora, InicioSesion: ahora, UltimaPeticion: ahora}
		return s.guardar()
	}
	nueva := ahora.Sub(r.UltimaPeticion) > VentanaSesion
	r.UltimaPeticion = ahora
	if nueva {
		r.InicioSesion = ahora
		return s.guardar()
	}
	return nil
}

// Completar marca el video como completado si el usuario lo empezó y ya pasó, al menos, el
// 90 % de su duración real desde entonces (si la duración es desconocida, solo exige haberlo empezado).
// Es idempotente: completar dos veces devuelve el mismo registro.
func (s *Store) Completar(usuario, video string, duracionSeg float64, ahora time.Time) (Registro, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.regs[par{usuario, video}]
	if !ok {
		return Registro{}, ErrSinInicio
	}
	if r.Completado {
		return *r, nil
	}
	if duracionSeg > 0 && ahora.Sub(r.InicioSesion).Seconds() < duracionSeg*UmbralVisto {
		return Registro{}, ErrIncompleto
	}
	t := ahora
	r.Completado, r.CompletadoEn = true, &t
	if err := s.guardar(); err != nil {
		r.Completado, r.CompletadoEn = false, nil
		return Registro{}, err
	}
	return *r, nil
}

// Estado devuelve el avance de un usuario, por id de video.
func (s *Store) Estado(usuario string) map[string]Registro {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Registro{}
	for k, r := range s.regs {
		if k.usuario == usuario {
			out[k.video] = *r
		}
	}
	return out
}

// Todos devuelve todos los registros (para los reportes del administrador).
func (s *Store) Todos() []Registro {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Registro, 0, len(s.regs))
	for _, r := range s.regs {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PrimerInicio.Before(out[j].PrimerInicio) })
	return out
}
