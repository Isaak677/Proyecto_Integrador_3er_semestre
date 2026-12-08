# Correspondencia entre el diagrama de clases (Fase 3) y el código

Diagrama actualizado: `diagrama_clases.png` (imagen para el PDF), `diagrama_clases.svg` y `diagrama_clases.drawio` (editable en https://app.diagrams.net). En rojo: lo que cambió o es nuevo respecto a la Fase 3.

## 1. Clases del diagrama y dónde están

| Clase / interfaz (Fase 3) | Paquete | Archivo | ¿Coincide? |
|---|---|---|---|
| `Cliente` | `internal/cliente` | `cliente.go` | Sí, con cambios en 3 métodos (sección 2) |
| `AccionesVideo` (interfaz) | `internal/cliente` | `cliente.go` | Sí, con cambios en 2 firmas |
| `Usuario` | `internal/modelo` | `modelo.go` | Sí, sin cambios |
| `Video` | `internal/modelo` | `modelo.go` | Sí, con campos nuevos |
| `Servidor` | `internal/servidor` | `servidor.go` | Sí, con cambios en `AtenderPeticion` |
| `Listado` | `internal/servidor` | `listado.go` | Sí, con cambios en 2 métodos |

Relaciones (con multiplicidad, observación de la Fase 2): `Cliente` implementa `AccionesVideo` (`var _ AccionesVideo = (*Cliente)(nil)` en `cliente.go`); `Cliente` tiene un `Usuario` (campo `usuarioActual`); `Servidor` tiene un `Listado` (campo `baseDeVideos`); `Listado` guarda `Video` (campo `videosGuardados`); `Cliente` se conecta al `Servidor` por HTTP. Multiplicidad: se conecta 0..* a 1; Cliente–Usuario 1 a 1; Servidor–Listado 1 a 1; Listado–Video 1 a 0..*. La realización (implementa) no lleva multiplicidad.

El diagrama muestra todos los campos de `Cliente`, `Servidor` y `Listado`, también los privados (`conexion`, `alMedir`, `maxBytes`, `interfaz`, `reloj`, `rutas`, `unaVez`, `mu`, `dir`), y los métodos privados de `Servidor` que aparecen en la tabla de pruebas (`coleccion`, `elemento`, `subir`, `eliminar`, `completar`, `exigirAdmin`).

## 2. Cambios al programar (qué cambió y por qué)

| # | Diseño (Fase 3) | Código | Por qué |
|---|---|---|---|
| 1 | `IniciarSesion(clave string) bool` | `IniciarSesion(usuario, clave, codigo string) error` | FastAPI necesita el usuario, y los administradores además un código de verificación. Devuelve `error` para decir qué falló (credenciales, bloqueo, servicio caído) en vez de solo `false`. |
| 2 | `VerListado() []Video` | `VerListado() ([]Video, error)` | Puede fallar (sin red, sesión vencida); un método que puede fallar devuelve `error`. |
| 3 | `PublicarVideo(v Video) error` | `PublicarVideo(v Video, rutaArchivo string) error` | Hay que indicar qué archivo se sube; `Video` solo trae los datos. |
| 4 | `Descargar(id string) error` | igual | Se agregó el campo privado `carpetaDescargas` y el método `RutaDescarga(id)`. |
| 5 | `Servidor.AtenderPeticion(mensaje string)` | `AtenderPeticion(w http.ResponseWriter, r *http.Request)` | El sistema usa HTTP: la petición no es un texto sino una solicitud con método, ruta, cabeceras y cuerpo. |
| 6 | `Servidor.puerto int`, `baseDeVideos Listado` | `puerto int`, `direccion string`, `baseDeVideos *Listado` | `direccion` es la IP donde escucha (`BIND_ADDR`). `*Listado` es un puntero porque el estado se comparte entre peticiones simultáneas. |
| 7 | `Listado.AgregarVideo(v Video)` | `AgregarVideo(v Video, contenido io.Reader, maxBytes int64) (Video, error)` | Recibe también el contenido del archivo: lo valida (firma MP4 y tamaño máximo), lo guarda en disco y le asigna el id. |
| 8 | `Listado.BuscarVideo(id) Video` | `BuscarVideo(id) (Video, error)` | Devuelve `ErrNoEncontrado` si no existe, en lugar de un `Video` vacío. |
| 9 | `Video{ID, Titulo, PesoMB}` | agrega `Categoria`, `Descripcion`, `Duracion`, `SubidoPor`, `Fecha` | Para filtrar por categoría, mostrar al administrador quién subió cada video y medir la capacitación (`Duracion` se lee del propio MP4). |
| 10 | — | `Cliente.VerInfo`, `Eliminar`, `CerrarSesion`, `Usuario`; `Listado.Listar`, `Eliminar` | Completan la gestión de videos (consultar un video, eliminarlo, cerrar la sesión en el servicio de autenticación). |
| 11 | — | Paquetes `auth`, `progreso`, `audit`, `config`, `web`, `xlsx` | Tareas de apoyo, cada una en su paquete: validar la sesión con FastAPI, seguimiento de capacitaciones, registro de eventos, variables de entorno, página web y reporte en Excel. |
| 12 | Solo cliente de consola | Se agrega una interfaz web servida por el mismo servidor | Facilita el uso a personas sin conocimientos técnicos (RNF-05). La página inicia sesión directo contra FastAPI; el servidor Go nunca recibe la contraseña. |
| 13 | — | `Servidor`: `avance`, `usuarios`, `registro`, `validador`, `maxBytes`, `interfaz`; `Cliente`: `urlAuth`, `token`, `conexion`, `alMedir` | `validador` consulta a FastAPI si el token es válido; `registro` escribe `video.log`; `avance` guarda quién completó cada video; `usuarios` trae la lista de empleados para los reportes; `maxBytes` limita la subida; `interfaz` sirve la página web; `urlAuth` es la dirección de FastAPI; `token` guarda la sesión solo en memoria; `conexion` es el cliente HTTP con tiempo de espera; `alMedir` anota cada tiempo en `metricas.csv`. |

## 3. Dónde se cumple cada operación (para la tabla de pruebas del PDF)

| Funcionalidad | Cliente (archivo y método) | Servidor (archivo y método) |
|---|---|---|
| Iniciar sesión (solo contra FastAPI) | `cliente/cliente.go`, `IniciarSesion` | FastAPI `/auth/login` |
| Validar la sesión en cada operación protegida | `cliente/cliente.go`, `hacer` (envía el token) | `auth/auth.go`, `ConSesion` y `ClienteHTTP.Validar` |
| Ver listado | `cliente/cliente.go`, `VerListado` | `servidor/videos.go`, `coleccion` |
| Ver datos de un video | `VerInfo` | `servidor/videos.go`, `elemento` |
| Descargar | `Descargar` | `servidor/videos.go`, `elemento` y `entregar` |
| Publicar (solo administrador) | `PublicarVideo` | `servidor/videos.go`, `subir`; `servidor/listado.go`, `AgregarVideo` |
| Eliminar (solo administrador) | `Eliminar` | `servidor/videos.go`, `eliminar`; `servidor/listado.go`, `Eliminar` |
| Rechazo de datos incorrectos | `PublicarVideo`, `Descargar` (validan antes de enviar) | `servidor/videos.go`, `subir` (título, categoría, descripción); `servidor/listado.go`, `AgregarVideo` (`ErrFormato`, `ErrTamano`) |
| Acceso sin sesión → 401; sin permiso → 403 | muestra el mensaje del servidor | `auth/auth.go`, `ConSesion`; `servidor/videos.go`, `exigirAdmin` |
| Servidor o FastAPI caídos | avisa y vuelve al menú (`hacer`, `IniciarSesion`) | `auth/auth.go`, `ClienteHTTP.Validar` (devuelve 503) |
| Registro de eventos | — | `audit/audit.go`, `Registrar` |
| Medición de tiempos (RNF-01) | `cmd/cliente/main.go`, `registrarMetrica` → `metricas.csv` | — |
| Seguimiento de capacitación | — | `servidor/videos.go`, `completar`; `progreso/progreso.go`, `RegistrarVista` y `Completar` |
| Reportes del administrador | — | `servidor/reportes.go`, `construir`; `servidor/reporte_xlsx.go`, `reporteXLSX` |

## 4. Cómo comprobar que coincide
```
go build ./...        # compila todo
go vet ./...          # revisión estática
go test ./...         # pruebas automáticas
```
