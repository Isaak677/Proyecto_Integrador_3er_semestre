package servidor

import (
	"bytes"
	"errors"
	"testing"

	"app-go/internal/modelo"
)

var mp4 = append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte{7}, 100)...)

func TestPersistenciaYEliminacion(t *testing.T) {
	dir := t.TempDir()
	s, _ := NuevoListado(dir)
	v, err := s.AgregarVideo(modelo.Video{Titulo: "a", Categoria: "x", SubidoPor: "adm"}, bytes.NewReader(mp4), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := NuevoListado(dir) // reabrir: los metadatos deben persistir
	if got, err := s2.BuscarVideo(v.ID); err != nil || got.Titulo != "a" {
		t.Fatalf("no persistió: %v %v", got, err)
	}
	if err := s2.Eliminar(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.BuscarVideo(v.ID); !errors.Is(err, ErrNoEncontrado) {
		t.Fatal("el video debería no existir")
	}
}

func TestRechazaNoMP4(t *testing.T) {
	s, _ := NuevoListado(t.TempDir())
	if _, err := s.AgregarVideo(modelo.Video{Titulo: "a"}, bytes.NewReader([]byte("texto plano largo......")), 1<<20); !errors.Is(err, ErrFormato) {
		t.Fatalf("esperaba ErrFormato, obtuve %v", err)
	}
}

func TestIDValido(t *testing.T) {
	for _, malo := range []string{"", "../x", "A", "a/b", "a.b"} {
		if IDValido(malo) {
			t.Errorf("%q no debería ser válido", malo)
		}
	}
}

func TestDuracionMP4(t *testing.T) {
	ftyp := []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 2, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}
	mvhd := make([]byte, 28)
	mvhd[3], mvhd[4], mvhd[5], mvhd[6], mvhd[7] = 28, 'm', 'v', 'h', 'd'
	mvhd[22], mvhd[23] = 0x03, 0xE8 // escala: 1000 unidades por segundo
	mvhd[26], mvhd[27] = 0x0B, 0xB8 // duración: 3000 unidades = 3 s
	moov := []byte{0, 0, 0, byte(8 + len(mvhd)), 'm', 'o', 'o', 'v'}
	contenido := append(append(ftyp, moov...), mvhd...)

	s, _ := NuevoListado(t.TempDir())
	v, err := s.AgregarVideo(modelo.Video{Titulo: "corto"}, bytes.NewReader(contenido), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if v.Duracion < 2.99 || v.Duracion > 3.01 {
		t.Fatalf("duración esperada 3 s, obtuve %v", v.Duracion)
	}
}
