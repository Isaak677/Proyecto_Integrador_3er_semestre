// Servidor de videos de capacitación. La autenticación la valida el servicio FastAPI.
package main

import (
	"log"

	"app-go/internal/config"
	"app-go/internal/servidor"
)

func main() {
	sv, err := servidor.Nuevo(config.CargarServidor())
	if err != nil {
		log.Fatal(err)
	}
	if err := sv.Iniciar(); err != nil {
		sv.Cerrar()
		log.Fatal(err)
	}
}
