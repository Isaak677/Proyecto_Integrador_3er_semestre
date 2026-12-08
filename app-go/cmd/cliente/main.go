// Cliente de consola del servidor de videos: inicia sesión en FastAPI y opera contra el servidor Go.
// Cada operación se mide y se agrega a metricas.csv (insumo para el análisis estadístico).
// Una entrada inválida muestra un aviso y vuelve al menú: el programa solo termina con la opción 0.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"app-go/internal/cliente"
	"app-go/internal/config"
	"app-go/internal/modelo"
)

type consola struct {
	entrada *bufio.Reader
	cerrada bool // la entrada se cerró (Ctrl+D / Ctrl+Z): no hay más datos que leer
}

func (k *consola) leer(pregunta string) string {
	fmt.Print(pregunta)
	linea, err := k.entrada.ReadString('\n')
	if err != nil && linea == "" {
		k.cerrada = true
		return ""
	}
	return strings.TrimSpace(linea)
}

// registrarMetrica agrega "fecha,operacion,codigo,ms" a metricas.csv.
func registrarMetrica(op string, codigo int, d time.Duration) {
	f, err := os.OpenFile("metricas.csv", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o640)
	if err != nil {
		fmt.Println("   (no se pudo abrir metricas.csv:", err, ")")
		return
	}
	ms := float64(d.Microseconds()) / 1000
	linea := fmt.Sprintf("%s,%s,%d,%.2f\n", time.Now().Format(time.RFC3339), op, codigo, ms)
	if info, err := f.Stat(); err == nil && info.Size() == 0 {
		linea = "fecha,operacion,codigo,ms\n" + linea
	}
	if _, err := f.WriteString(linea); err != nil {
		fmt.Println("   (no se pudo guardar la métrica:", err, ")")
	}
	if err := f.Close(); err != nil {
		fmt.Println("   (no se pudo cerrar metricas.csv:", err, ")")
	}
	fmt.Printf("   (%s: HTTP %d, %.1f ms)\n", op, codigo, ms)
}

// iniciarSesion pide los datos y reintenta hasta lograrlo o hasta que la persona decida salir.
func iniciarSesion(c *cliente.Cliente, k *consola) bool {
	fmt.Println("Aviso: la contraseña se ve al escribirla; no compartan capturas de este paso.")
	for !k.cerrada {
		usuario := k.leer("Usuario: ")
		clave := k.leer("Contraseña: ")
		codigo := k.leer("Código TOTP (solo administradores, Enter para omitir): ")
		if k.cerrada {
			break
		}
		err := c.IniciarSesion(usuario, clave, codigo)
		if err == nil {
			return true
		}
		fmt.Println("No se pudo iniciar sesión:", err)
		if k.leer("Pulse Enter para intentar de nuevo o escriba 0 para salir: ") == "0" {
			break
		}
	}
	return false
}

func mostrarListado(a cliente.AccionesVideo) error {
	lista, err := a.VerListado()
	if err != nil {
		return err
	}
	imprimir(lista)
	return nil
}

func imprimir(lista []modelo.Video) {
	for _, v := range lista {
		fmt.Printf("  %-16s %-30s [%s] %.2f MB, por %s\n", v.ID, v.Titulo, v.Categoria, v.PesoMB, v.SubidoPor)
	}
	fmt.Printf("  %d video(s)\n", len(lista))
}

func main() {
	c := cliente.Nuevo(config.CargarCliente())
	c.RegistrarMetricas(registrarMetrica)
	k := &consola{entrada: bufio.NewReader(os.Stdin)}
	var acciones cliente.AccionesVideo = c

	fmt.Println("== Cliente de videos ==")
	if !iniciarSesion(c, k) {
		return
	}
	defer func() {
		if err := c.CerrarSesion(); err != nil {
			fmt.Println("Aviso:", err)
		}
	}()
	u := c.Usuario()
	rol := "empleado"
	if u.EsAdmin {
		rol = "administrador"
	}
	fmt.Printf("Sesión iniciada como %s (rol: %s)\n", u.Nombre, rol)

	for !k.cerrada {
		fmt.Print("\n1) Ver listado  2) Ver datos de un video  3) Descargar")
		if u.EsAdmin {
			fmt.Print("  4) Publicar  5) Eliminar")
		}
		fmt.Println("  0) Salir")
		var err error
		switch k.leer("Opción: ") {
		case "1":
			if cat := k.leer("Categoría (Enter = todas): "); cat == "" {
				err = mostrarListado(acciones)
			} else {
				var lista []modelo.Video
				if lista, err = c.VerListadoPorCategoria(cat); err == nil {
					imprimir(lista)
				}
			}
		case "2":
			var v *modelo.Video
			if v, err = c.VerInfo(k.leer("ID: ")); err == nil {
				fmt.Printf("  %s | %s | %s | %s | %.2f MB | %s\n", v.ID, v.Titulo, v.Categoria, v.Descripcion, v.PesoMB, v.Fecha.Format("2006-01-02 15:04"))
			}
		case "3":
			id := k.leer("ID: ")
			if err = acciones.Descargar(id); err == nil {
				fmt.Println("  Guardado en", c.RutaDescarga(id))
			}
		case "4":
			if !u.EsAdmin {
				fmt.Println("  Esa opción es solo para administradores.")
				break
			}
			ruta := k.leer("Ruta del .mp4: ")
			v := modelo.Video{Titulo: k.leer("Título: "), Categoria: k.leer("Categoría (Enter = general): "), Descripcion: k.leer("Descripción: ")}
			if err = acciones.PublicarVideo(v, ruta); err == nil {
				fmt.Println("  Video publicado correctamente.")
			}
		case "5":
			if !u.EsAdmin {
				fmt.Println("  Esa opción es solo para administradores.")
				break
			}
			id := k.leer("ID a eliminar: ")
			if k.leer("¿Seguro? Esta acción no se puede deshacer. Escriba s para confirmar: ") != "s" {
				fmt.Println("  Cancelado: no se eliminó nada.")
				break
			}
			if err = c.Eliminar(id); err == nil {
				fmt.Println("  Video eliminado.")
			}
		case "0":
			return
		default:
			fmt.Println("  Opción no válida: escriba un número del menú.")
		}
		if err != nil {
			fmt.Println("  Error:", err)
		}
	}
}
