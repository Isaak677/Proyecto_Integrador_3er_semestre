// Package cliente es el lado cliente del sistema (diagrama de clases, Fase 3): la clase Cliente inicia
// sesión en el servicio de autenticación (FastAPI) y usa las acciones de video del servidor.
// Cada operación mide su tiempo de respuesta (insumo para RNF-01 y la estadística).
package cliente

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"app-go/internal/config"
	"app-go/internal/modelo"
)

// AccionesVideo son las operaciones de video que ofrece el cliente (interfaz del diagrama).
// Cambios respecto al diseño: VerListado y Descargar devuelven error (fallan si no hay red o sesión) y
// PublicarVideo recibe además la ruta del archivo que se va a subir.
type AccionesVideo interface {
	VerListado() ([]modelo.Video, error)
	Descargar(id string) error
	PublicarVideo(v modelo.Video, rutaArchivo string) error
}

var patronID = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// Cliente guarda la dirección del servidor, quién inició sesión y el token de la sesión (solo en memoria).
type Cliente struct {
	ipServidor       string
	urlAuth          string
	carpetaDescargas string
	conexion         *http.Client
	usuarioActual    modelo.Usuario
	token            string
	alMedir          func(operacion string, codigo int, d time.Duration)
}

var _ AccionesVideo = (*Cliente)(nil)

// Nuevo crea un cliente con tiempos de espera razonables.
func Nuevo(cfg config.Cliente) *Cliente {
	return &Cliente{
		ipServidor:       strings.TrimRight(cfg.ServidorURL, "/"),
		urlAuth:          strings.TrimRight(cfg.AuthURL, "/"),
		carpetaDescargas: cfg.Descargas,
		conexion:         &http.Client{Timeout: 2 * time.Minute},
	}
}

// RegistrarMetricas define qué hacer tras cada operación: nombre, código HTTP (0 si falló la red) y duración.
func (c *Cliente) RegistrarMetricas(fn func(operacion string, codigo int, d time.Duration)) {
	c.alMedir = fn
}

// Usuario devuelve quién inició sesión (vacío si nadie lo ha hecho).
func (c *Cliente) Usuario() modelo.Usuario { return c.usuarioActual }

// ErrAPI es un error devuelto por el servidor con su código HTTP.
type ErrAPI struct {
	Codigo  int
	Detalle string
}

func (e *ErrAPI) Error() string { return fmt.Sprintf("%s (código %d)", e.Detalle, e.Codigo) }

func (c *Cliente) medir(op string, inicio time.Time, codigo *int) {
	if c.alMedir != nil {
		c.alMedir(op, *codigo, time.Since(inicio))
	}
}

func leerError(resp *http.Response) error {
	var e struct {
		Detalle string `json:"detalle"`
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil || json.Unmarshal(b, &e) != nil || e.Detalle == "" {
		e.Detalle = http.StatusText(resp.StatusCode)
	}
	return &ErrAPI{Codigo: resp.StatusCode, Detalle: e.Detalle}
}

// IniciarSesion envía usuario, contraseña y (solo administradores) el código TOTP directamente al servicio
// de autenticación. La contraseña no se guarda: solo se conserva el token que devuelve el servicio.
func (c *Cliente) IniciarSesion(usuario, clave, codigo string) (err error) {
	inicio, cod := time.Now(), 0
	defer func() { c.medir("login", inicio, &cod) }()
	if strings.TrimSpace(usuario) == "" || clave == "" {
		return errors.New("escriba su usuario y su contraseña")
	}
	cuerpo := map[string]string{"usuario": usuario, "clave": clave}
	if codigo != "" {
		cuerpo["codigo"] = codigo
	}
	b, err := json.Marshal(cuerpo)
	if err != nil {
		return err
	}
	resp, err := c.conexion.Post(c.urlAuth+"/auth/login", "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("no se pudo conectar con el servicio de inicio de sesión (%s): revise la red o avise a soporte: %w", c.urlAuth, err)
	}
	defer resp.Body.Close()
	cod = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		return leerError(resp)
	}
	var r struct {
		Token string `json:"token"`
		Rol   string `json:"rol"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Token == "" {
		return errors.New("el servicio de inicio de sesión respondió algo inesperado")
	}
	c.token = r.Token
	c.usuarioActual = modelo.Usuario{ID: usuario, Nombre: usuario, EsAdmin: r.Rol == "administrador"}
	return nil
}

// CerrarSesion invalida el token en el servicio de autenticación y lo borra de la memoria.
func (c *Cliente) CerrarSesion() error {
	if c.token == "" {
		return nil
	}
	token := c.token
	c.token, c.usuarioActual = "", modelo.Usuario{}
	req, err := http.NewRequest("POST", c.urlAuth+"/auth/logout", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.conexion.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo avisar el cierre de sesión al servicio de autenticación: %w", err)
	}
	return resp.Body.Close()
}

func (c *Cliente) hacer(op, metodo, ruta string, cuerpo io.Reader, tipo string) (*http.Response, error) {
	inicio, cod := time.Now(), 0
	defer func() { c.medir(op, inicio, &cod) }()
	if c.token == "" {
		return nil, errors.New("primero debe iniciar sesión")
	}
	req, err := http.NewRequest(metodo, c.ipServidor+ruta, cuerpo)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if tipo != "" {
		req.Header.Set("Content-Type", tipo)
	}
	resp, err := c.conexion.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no se pudo conectar con el servidor de videos (%s): revise la dirección y la red: %w", c.ipServidor, err)
	}
	cod = resp.StatusCode
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, leerError(resp)
	}
	return resp, nil
}

// VerListado devuelve todos los videos.
func (c *Cliente) VerListado() ([]modelo.Video, error) { return c.VerListadoPorCategoria("") }

// VerListadoPorCategoria devuelve los videos de una categoría ("" = todos).
func (c *Cliente) VerListadoPorCategoria(categoria string) ([]modelo.Video, error) {
	ruta := "/videos"
	if categoria != "" {
		ruta += "?categoria=" + url.QueryEscape(categoria)
	}
	resp, err := c.hacer("listar", "GET", ruta, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var lista []modelo.Video
	if err := json.NewDecoder(resp.Body).Decode(&lista); err != nil {
		return nil, fmt.Errorf("el servidor envió una lista ilegible: %w", err)
	}
	return lista, nil
}

// VerInfo devuelve los metadatos de un video.
func (c *Cliente) VerInfo(id string) (*modelo.Video, error) {
	if !patronID.MatchString(id) {
		return nil, errIDInvalido
	}
	resp, err := c.hacer("info", "GET", "/videos/"+id+"/info", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var v modelo.Video
	if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
		return nil, fmt.Errorf("el servidor envió datos ilegibles: %w", err)
	}
	return &v, nil
}

var errIDInvalido = errors.New("el identificador del video no es válido (solo letras minúsculas, números y guiones)")

// RutaDescarga indica dónde se guardará el video descargado.
func (c *Cliente) RutaDescarga(id string) string { return filepath.Join(c.carpetaDescargas, id+".mp4") }

// Descargar guarda el video en la carpeta de descargas.
func (c *Cliente) Descargar(id string) error {
	if !patronID.MatchString(id) { // también evita que un id escriba fuera de la carpeta de descargas
		return errIDInvalido
	}
	resp, err := c.hacer("descargar", "GET", "/videos/"+id+"/descargar", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := os.MkdirAll(c.carpetaDescargas, 0o750); err != nil {
		return fmt.Errorf("no se pudo crear la carpeta de descargas: %w", err)
	}
	f, err := os.Create(c.RutaDescarga(id))
	if err != nil {
		return fmt.Errorf("no se pudo crear el archivo de descarga: %w", err)
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		return errors.Join(fmt.Errorf("la descarga se interrumpió: %w", err), f.Close())
	}
	return f.Close()
}

// PublicarVideo envía un .mp4 con su título, categoría y descripción (solo administrador).
func (c *Cliente) PublicarVideo(v modelo.Video, rutaArchivo string) error {
	if strings.TrimSpace(v.Titulo) == "" {
		return errors.New("el video necesita un título")
	}
	if !strings.EqualFold(filepath.Ext(rutaArchivo), ".mp4") {
		return errors.New("el archivo debe ser un video MP4 (su nombre termina en .mp4)")
	}
	f, err := os.Open(rutaArchivo)
	if err != nil {
		return fmt.Errorf("no se pudo abrir el archivo: %w", err)
	}
	defer f.Close()
	if v.Categoria == "" {
		v.Categoria = "general"
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := escribirFormulario(mw, f, v, filepath.Base(rutaArchivo))
		pw.CloseWithError(err) // si err es nil, el lector recibe el fin normal
	}()
	resp, err := c.hacer("subir", "POST", "/videos", pr, mw.FormDataContentType())
	if err != nil {
		pr.CloseWithError(err)
		return err
	}
	return resp.Body.Close()
}

func escribirFormulario(mw *multipart.Writer, f io.Reader, v modelo.Video, nombre string) error {
	for campo, valor := range map[string]string{"titulo": v.Titulo, "categoria": v.Categoria, "descripcion": v.Descripcion} {
		if err := mw.WriteField(campo, valor); err != nil {
			return err
		}
	}
	fw, err := mw.CreateFormFile("archivo", nombre)
	if err != nil {
		return err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return err
	}
	return mw.Close()
}

// Eliminar borra un video (solo administrador).
func (c *Cliente) Eliminar(id string) error {
	if !patronID.MatchString(id) {
		return errIDInvalido
	}
	resp, err := c.hacer("eliminar", "DELETE", "/videos/"+id, nil, "")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}
