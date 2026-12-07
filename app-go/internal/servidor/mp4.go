package servidor

import (
	"encoding/binary"
	"io"
	"os"
)

// duracionMP4 lee la duración real (en segundos) desde la cabecera «mvhd» de un MP4.
// Devuelve 0 si no puede determinarla (el sistema sigue funcionando sin ese dato).
func duracionMP4(ruta string) float64 {
	f, err := os.Open(ruta)
	if err != nil {
		return 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0
	}
	return recorrerCajas(f, 0, info.Size())
}

func recorrerCajas(f *os.File, ini, fin int64) float64 {
	pos := ini
	for pos+8 <= fin {
		var cab [8]byte
		if _, err := f.ReadAt(cab[:], pos); err != nil {
			return 0
		}
		tam := int64(binary.BigEndian.Uint32(cab[0:4]))
		tipo := string(cab[4:8])
		cabLen := int64(8)
		switch tam {
		case 1: // tamaño de 64 bits
			var ext [8]byte
			if _, err := f.ReadAt(ext[:], pos+8); err != nil {
				return 0
			}
			tam, cabLen = int64(binary.BigEndian.Uint64(ext[:])), 16
		case 0: // la caja llega hasta el final del archivo
			tam = fin - pos
		}
		if tam < cabLen || pos+tam > fin {
			return 0
		}
		switch tipo {
		case "moov":
			return recorrerCajas(f, pos+cabLen, pos+tam)
		case "mvhd":
			return leerMvhd(f, pos+cabLen)
		}
		pos += tam
	}
	return 0
}

func leerMvhd(f *os.File, pos int64) float64 {
	var b [32]byte
	n, err := f.ReadAt(b[:], pos)
	if err != nil && err != io.EOF { // llegar al final del archivo es normal: n dice cuánto se leyó
		return 0
	}
	if n < 20 {
		return 0
	}
	var escala uint32
	var dur uint64
	if b[0] == 1 { // versión 1: tiempos de 64 bits
		if n < 32 {
			return 0
		}
		escala = binary.BigEndian.Uint32(b[20:24])
		dur = binary.BigEndian.Uint64(b[24:32])
	} else {
		escala = binary.BigEndian.Uint32(b[12:16])
		dur = uint64(binary.BigEndian.Uint32(b[16:20]))
	}
	if escala == 0 {
		return 0
	}
	return float64(dur) / float64(escala)
}
