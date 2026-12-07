package progreso

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

func TestSesionesYCompletar(t *testing.T) {
	dir := t.TempDir()
	s, _ := Abrir(dir)
	if _, err := s.Completar("ana", "v-1", 10, t0); !errors.Is(err, ErrSinInicio) {
		t.Fatalf("esperaba ErrSinInicio, obtuve %v", err)
	}
	s.RegistrarVista("ana", "v-1", t0)
	s.RegistrarVista("ana", "v-1", t0.Add(3*time.Second)) // otra petición de la misma visualización
	if _, err := s.Completar("ana", "v-1", 10, t0.Add(5*time.Second)); !errors.Is(err, ErrIncompleto) {
		t.Fatalf("esperaba ErrIncompleto, obtuve %v", err)
	}
	r, err := s.Completar("ana", "v-1", 10, t0.Add(10*time.Second))
	if err != nil || !r.Completado || r.CompletadoEn == nil {
		t.Fatalf("no se completó: %+v %v", r, err)
	}

	// persiste al reabrir
	s2, _ := Abrir(dir)
	if !s2.Estado("ana")["v-1"].Completado || len(s2.Estado("luis")) != 0 {
		t.Fatal("el estado no persistió o se mezcló entre usuarios")
	}
}

func TestVisualizacionNuevaTrasPausaLarga(t *testing.T) {
	s, _ := Abrir(t.TempDir())
	s.RegistrarVista("ana", "v-1", t0)
	vuelve := t0.Add(2 * time.Hour)
	s.RegistrarVista("ana", "v-1", vuelve) // pausa > 30 min: empieza una visualización nueva
	if _, err := s.Completar("ana", "v-1", 100, vuelve.Add(10*time.Second)); !errors.Is(err, ErrIncompleto) {
		t.Fatalf("el tiempo debe contarse desde la visualización nueva: %v", err)
	}
}

func TestDuracionDesconocidaSoloExigeInicio(t *testing.T) {
	s, _ := Abrir(t.TempDir())
	s.RegistrarVista("ana", "v-1", t0)
	if _, err := s.Completar("ana", "v-1", 0, t0); err != nil {
		t.Fatalf("con duración desconocida debería aceptar: %v", err)
	}
}
