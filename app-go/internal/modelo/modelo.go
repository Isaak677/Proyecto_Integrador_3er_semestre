// Package modelo define los datos que comparten el cliente y el servidor (clases Video y Usuario del diagrama).
package modelo

import "time"

// Video describe un video de capacitación.
type Video struct {
	ID          string    `json:"id"`
	Titulo      string    `json:"titulo"`
	PesoMB      float64   `json:"peso_mb"`
	Categoria   string    `json:"categoria"`
	Descripcion string    `json:"descripcion"`
	Duracion    float64   `json:"duracion_seg"`
	SubidoPor   string    `json:"subido_por"`
	Fecha       time.Time `json:"fecha"`
}

// Usuario es la persona que inició sesión en el cliente.
type Usuario struct {
	ID      string
	Nombre  string
	EsAdmin bool
}
