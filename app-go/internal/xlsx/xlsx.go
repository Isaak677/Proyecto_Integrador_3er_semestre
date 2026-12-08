// Package xlsx escribe libros de Excel (.xlsx) con formato (colores, bordes, anchos, filtros y
// encabezados fijos) usando solo la biblioteca estándar.
// Las escrituras sobre strings.Builder (fmt.Fprintf) no pueden fallar, por eso no se revisa su error.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Estilo es uno de los formatos predefinidos (paleta beige/tierra del sistema).
type Estilo int

const (
	Normal Estilo = iota
	Titulo
	Subtitulo
	Seccion
	Encabezado
	Texto
	TextoCentro
	Numero
	Porcentaje
	FechaHora
	Duracion
	Etiqueta
	Completado
	EnProgreso
	Pendiente
)

// Celda guarda un valor (string, int, float64, time.Time, time.Duration o nil) y su estilo.
type Celda struct {
	V interface{}
	E Estilo
}

// Hoja describe una hoja del libro.
type Hoja struct {
	Nombre         string
	Anchos         []float64       // ancho de cada columna
	Filas          [][]Celda       // fila 1 = Filas[0]
	Altos          map[int]float64 // altura personalizada por número de fila (1 = primera)
	FilaEncabezado int             // 0 = ninguna; si no, esa fila lleva filtro y queda fija al desplazar
	ColumnasFijas  int             // columnas que quedan fijas al desplazar
	Combinar       []string        // rangos combinados, por ejemplo "A1:F1"
	SinCuadricula  bool
	Apaisada       bool
}

type formato struct {
	num, fuente, relleno, borde int
	horizontal                  string
	ajustar                     bool
}

// Mismo orden que las constantes de Estilo.
var formatos = []formato{
	Normal:      {0, 0, 0, 0, "", false},
	Titulo:      {0, 3, 0, 0, "left", false},
	Subtitulo:   {0, 4, 0, 0, "left", true},
	Seccion:     {0, 8, 0, 0, "left", false},
	Encabezado:  {0, 2, 2, 1, "center", true},
	Texto:       {0, 0, 0, 1, "left", true},
	TextoCentro: {0, 0, 0, 1, "center", true},
	Numero:      {1, 0, 0, 1, "center", false},
	Porcentaje:  {9, 0, 0, 1, "center", false},
	FechaHora:   {164, 0, 0, 1, "center", false},
	Duracion:    {165, 0, 0, 1, "center", false},
	Etiqueta:    {0, 1, 3, 1, "left", true},
	Completado:  {0, 5, 4, 1, "center", true},
	EnProgreso:  {0, 6, 5, 1, "center", true},
	Pendiente:   {0, 7, 6, 1, "center", true},
}

const (
	cabecera  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	nsMain    = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	nsRel     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsPaquete = "http://schemas.openxmlformats.org/package/2006/relationships"
	tipoRel   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
)

const estilosXML = cabecera + `<styleSheet xmlns="` + nsMain + `">` +
	`<numFmts count="2"><numFmt numFmtId="164" formatCode="dd/mm/yyyy\ hh:mm"/><numFmt numFmtId="165" formatCode="[h]:mm:ss"/></numFmts>` +
	`<fonts count="9">` +
	`<font><sz val="11"/><color rgb="FF594738"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="11"/><color rgb="FF594738"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="11"/><color rgb="FFFFFFFF"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="18"/><color rgb="FF594738"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><i/><sz val="10"/><color rgb="FF6A665F"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="11"/><color rgb="FF33402A"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="11"/><color rgb="FF7A5200"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="11"/><color rgb="FF8F3A28"/><name val="Calibri"/><family val="2"/></font>` +
	`<font><b/><sz val="13"/><color rgb="FF594738"/><name val="Calibri"/><family val="2"/></font>` +
	`</fonts>` +
	`<fills count="7">` +
	`<fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FF594738"/><bgColor indexed="64"/></patternFill></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFE8DDCC"/><bgColor indexed="64"/></patternFill></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFE6EADD"/><bgColor indexed="64"/></patternFill></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFF6EAC8"/><bgColor indexed="64"/></patternFill></fill>` +
	`<fill><patternFill patternType="solid"><fgColor rgb="FFF4E1DA"/><bgColor indexed="64"/></patternFill></fill>` +
	`</fills>` +
	`<borders count="2"><border><left/><right/><top/><bottom/><diagonal/></border>` +
	`<border><left style="thin"><color rgb="FFC9BBA5"/></left><right style="thin"><color rgb="FFC9BBA5"/></right>` +
	`<top style="thin"><color rgb="FFC9BBA5"/></top><bottom style="thin"><color rgb="FFC9BBA5"/></bottom><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>`

func estilosCompletos() string {
	var b strings.Builder
	b.WriteString(estilosXML)
	fmt.Fprintf(&b, `<cellXfs count="%d">`, len(formatos))
	for _, f := range formatos {
		fmt.Fprintf(&b, `<xf numFmtId="%d" fontId="%d" fillId="%d" borderId="%d" xfId="0" applyNumberFormat="1" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1"><alignment`, f.num, f.fuente, f.relleno, f.borde)
		if f.horizontal != "" {
			fmt.Fprintf(&b, ` horizontal="%s"`, f.horizontal)
		}
		b.WriteString(` vertical="center"`)
		if f.ajustar {
			b.WriteString(` wrapText="1"`)
		}
		b.WriteString(`/></xf>`)
	}
	b.WriteString(`</cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`)
	return b.String()
}

// Escribir genera el libro completo y lo envía a w.
func Escribir(w io.Writer, hojas []Hoja) error {
	zw := zip.NewWriter(w)
	agregar := func(nombre, contenido string) error {
		f, err := zw.Create(nombre)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, contenido)
		return err
	}

	tipos := cabecera + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>` +
		`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
		`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`
	libro := cabecera + `<workbook xmlns="` + nsMain + `" xmlns:r="` + nsRel + `"><bookViews><workbookView/></bookViews><sheets>`
	relaciones := cabecera + `<Relationships xmlns="` + nsPaquete + `">`
	for i, h := range hojas {
		n := i + 1
		tipos += fmt.Sprintf(`<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		libro += fmt.Sprintf(`<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, escapar(nombreHoja(h.Nombre)), n, n)
		relaciones += fmt.Sprintf(`<Relationship Id="rId%d" Type="%sworksheet" Target="worksheets/sheet%d.xml"/>`, n, tipoRel, n)
		if err := agregar(fmt.Sprintf("xl/worksheets/sheet%d.xml", n), xmlHoja(h, i == 0)); err != nil {
			return err
		}
	}
	tipos += `</Types>`
	libro += `</sheets></workbook>`
	relaciones += fmt.Sprintf(`<Relationship Id="rId%d" Type="%sstyles" Target="styles.xml"/></Relationships>`, len(hojas)+1, tipoRel)
	raiz := cabecera + `<Relationships xmlns="` + nsPaquete + `"><Relationship Id="rId1" Type="` + tipoRel + `officeDocument" Target="xl/workbook.xml"/></Relationships>`

	for _, p := range []struct{ nombre, contenido string }{
		{"[Content_Types].xml", tipos}, {"_rels/.rels", raiz}, {"xl/workbook.xml", libro},
		{"xl/_rels/workbook.xml.rels", relaciones}, {"xl/styles.xml", estilosCompletos()},
	} {
		if err := agregar(p.nombre, p.contenido); err != nil {
			return err
		}
	}
	return zw.Close()
}

// nombreHoja respeta las reglas de Excel: máximo 31 caracteres y sin []:*?/\
func nombreHoja(n string) string {
	n = strings.NewReplacer("[", "(", "]", ")", ":", "-", "*", "", "?", "", "/", "-", `\`, "-").Replace(n)
	if r := []rune(n); len(r) > 31 {
		n = string(r[:31])
	}
	if n == "" {
		n = "Hoja"
	}
	return n
}

func escapar(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s)) // también sustituye los caracteres no válidos en XML
	return b.String()
}

// columna convierte 0 → A, 25 → Z, 26 → AA.
func columna(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

// holgura evita que un valor como 11:00:00 quede un instante por debajo y Excel muestre 10:59.
const holgura = 1e-8 // días (≈ 1 milisegundo)

// serial convierte una fecha a número de Excel (días desde 1899-12-30), en hora local.
func serial(t time.Time) float64 {
	t = t.In(time.Local)
	y, m, d := t.Date()
	dias := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Hours() / 24
	seg := t.Hour()*3600 + t.Minute()*60 + t.Second()
	return dias + float64(seg)/86400 + holgura
}

func xmlCelda(b *strings.Builder, ref string, c Celda) {
	est := int(c.E)
	switch v := c.V.(type) {
	case nil:
		fmt.Fprintf(b, `<c r="%s" s="%d"/>`, ref, est)
	case string:
		if v == "" {
			fmt.Fprintf(b, `<c r="%s" s="%d"/>`, ref, est)
			return
		}
		fmt.Fprintf(b, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, est, escapar(v))
	case int:
		fmt.Fprintf(b, `<c r="%s" s="%d"><v>%d</v></c>`, ref, est, v)
	case float64:
		fmt.Fprintf(b, `<c r="%s" s="%d"><v>%s</v></c>`, ref, est, strconv.FormatFloat(v, 'f', -1, 64))
	case time.Time:
		fmt.Fprintf(b, `<c r="%s" s="%d"><v>%s</v></c>`, ref, est, strconv.FormatFloat(serial(v), 'f', 10, 64))
	case time.Duration:
		fmt.Fprintf(b, `<c r="%s" s="%d"><v>%s</v></c>`, ref, est, strconv.FormatFloat(v.Seconds()/86400+holgura, 'f', 10, 64))
	default:
		fmt.Fprintf(b, `<c r="%s" s="%d" t="inlineStr"><is><t>%s</t></is></c>`, ref, est, escapar(fmt.Sprint(v)))
	}
}

func xmlHoja(h Hoja, activa bool) string {
	cols := len(h.Anchos)
	for _, f := range h.Filas {
		if len(f) > cols {
			cols = len(f)
		}
	}
	if cols == 0 {
		cols = 1
	}
	filas := len(h.Filas)
	if filas == 0 {
		filas = 1
	}

	var b strings.Builder
	b.WriteString(cabecera + `<worksheet xmlns="` + nsMain + `" xmlns:r="` + nsRel + `">`)
	b.WriteString(`<sheetPr><pageSetUpPr fitToPage="1"/></sheetPr>`)
	fmt.Fprintf(&b, `<dimension ref="A1:%s%d"/>`, columna(cols-1), filas)

	b.WriteString(`<sheetViews><sheetView workbookViewId="0"`)
	if activa {
		b.WriteString(` tabSelected="1"`)
	}
	if h.SinCuadricula {
		b.WriteString(` showGridLines="0"`)
	}
	b.WriteString(`>`)
	if h.FilaEncabezado > 0 || h.ColumnasFijas > 0 {
		arriba := h.FilaEncabezado
		celda := fmt.Sprintf("%s%d", columna(h.ColumnasFijas), arriba+1)
		panel := "bottomLeft"
		b.WriteString(`<pane`)
		if h.ColumnasFijas > 0 {
			fmt.Fprintf(&b, ` xSplit="%d"`, h.ColumnasFijas)
		}
		if arriba > 0 {
			fmt.Fprintf(&b, ` ySplit="%d"`, arriba)
		}
		switch {
		case h.ColumnasFijas > 0 && arriba > 0:
			panel = "bottomRight"
		case h.ColumnasFijas > 0:
			panel, celda = "topRight", fmt.Sprintf("%s1", columna(h.ColumnasFijas))
		}
		fmt.Fprintf(&b, ` topLeftCell="%s" activePane="%s" state="frozen"/><selection pane="%s" activeCell="%s" sqref="%s"/>`, celda, panel, panel, celda, celda)
	}
	b.WriteString(`</sheetView></sheetViews><sheetFormatPr defaultRowHeight="18" customHeight="1"/>`)

	if len(h.Anchos) > 0 {
		b.WriteString(`<cols>`)
		for i, a := range h.Anchos {
			fmt.Fprintf(&b, `<col min="%d" max="%d" width="%s" customWidth="1"/>`, i+1, i+1, strconv.FormatFloat(a, 'f', -1, 64))
		}
		b.WriteString(`</cols>`)
	}

	b.WriteString(`<sheetData>`)
	for i, fila := range h.Filas {
		n := i + 1
		fmt.Fprintf(&b, `<row r="%d"`, n)
		if alto, ok := h.Altos[n]; ok {
			fmt.Fprintf(&b, ` ht="%s" customHeight="1"`, strconv.FormatFloat(alto, 'f', -1, 64))
		}
		b.WriteString(`>`)
		for j, c := range fila {
			xmlCelda(&b, fmt.Sprintf("%s%d", columna(j), n), c)
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)

	if h.FilaEncabezado > 0 && len(h.Filas) > h.FilaEncabezado {
		fmt.Fprintf(&b, `<autoFilter ref="A%d:%s%d"/>`, h.FilaEncabezado, columna(cols-1), len(h.Filas))
	}
	if len(h.Combinar) > 0 {
		fmt.Fprintf(&b, `<mergeCells count="%d">`, len(h.Combinar))
		for _, m := range h.Combinar {
			fmt.Fprintf(&b, `<mergeCell ref="%s"/>`, m)
		}
		b.WriteString(`</mergeCells>`)
	}
	orient := "portrait"
	if h.Apaisada {
		orient = "landscape"
	}
	fmt.Fprintf(&b, `<pageMargins left="0.5" right="0.5" top="0.6" bottom="0.6" header="0.3" footer="0.3"/><pageSetup paperSize="9" orientation="%s" fitToWidth="1" fitToHeight="0"/></worksheet>`, orient)
	return b.String()
}
