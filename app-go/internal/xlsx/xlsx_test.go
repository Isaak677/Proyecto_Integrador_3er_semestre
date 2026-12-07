package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func leerZip(t *testing.T, datos []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(datos), int64(len(datos)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestEscribirGeneraPartesBienFormadas(t *testing.T) {
	var buf bytes.Buffer
	err := Escribir(&buf, []Hoja{
		{Nombre: "Resumen", Anchos: []float64{20, 10}, SinCuadricula: true,
			Filas: [][]Celda{{{"Título & <prueba>", Titulo}}, {{"Dato", Etiqueta}, {42, Numero}}}, Combinar: []string{"A1:B1"}},
		{Nombre: "Detalle", Anchos: []float64{12, 12}, FilaEncabezado: 1, ColumnasFijas: 1,
			Filas: [][]Celda{{{"A", Encabezado}, {"B", Encabezado}}, {{"x", Texto}, {0.5, Porcentaje}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	partes := leerZip(t, buf.Bytes())
	for _, n := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml", "xl/worksheets/sheet2.xml"} {
		c, ok := partes[n]
		if !ok {
			t.Fatalf("falta %s", n)
		}
		d := xml.NewDecoder(strings.NewReader(c))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s no es XML válido: %v", n, err)
			}
		}
	}
	if !strings.Contains(partes["xl/worksheets/sheet1.xml"], "Título &amp; &lt;prueba&gt;") {
		t.Error("el texto no se escapó")
	}
	if !strings.Contains(partes["xl/worksheets/sheet2.xml"], `<autoFilter ref="A1:B2"/>`) || !strings.Contains(partes["xl/worksheets/sheet2.xml"], `state="frozen"`) {
		t.Error("faltan filtro o encabezado fijo")
	}
}

func TestCaracteresInvalidosYNombresDeHoja(t *testing.T) {
	if got := escapar("a\x00b\x1fc"); strings.ContainsAny(got, "\x00\x1f") {
		t.Errorf("quedaron caracteres no válidos: %q", got)
	}
	if got := nombreHoja("A/B:[C]*?" + strings.Repeat("x", 40)); len([]rune(got)) > 31 || strings.ContainsAny(got, `/:[]*?\`) {
		t.Errorf("nombre de hoja inválido: %q", got)
	}
}

func TestColumnaYSerial(t *testing.T) {
	for i, esperado := range map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 701: "ZZ", 702: "AAA"} {
		if got := columna(i); got != esperado {
			t.Errorf("columna(%d) = %s, esperaba %s", i, got, esperado)
		}
	}
	anterior := time.Local
	time.Local = time.UTC
	defer func() { time.Local = anterior }()
	if s := serial(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)); math.Abs(s-46351.4166667) > 1e-4 {
		t.Errorf("serial = %v", s)
	}
}
