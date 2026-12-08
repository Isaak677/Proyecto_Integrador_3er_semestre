# app-go — Gestión de videos (cliente-servidor en Go)

Servidor y cliente de consola en Go, **solo biblioteca estándar** (no hay que instalar paquetes). Requiere Go 1.20 o superior (https://go.dev/dl/).
El servidor no guarda sesiones ni contraseñas: en cada solicitud consulta `POST /auth/validar` del servicio FastAPI y usa **el rol que ese servicio responde** (C-05). Si el servicio no responde, se deniega (falla cerrado).

## Estructura
La estructura sigue el diagrama de clases de la Fase 3 (`docs/diagrama_clases.png`): el lado **cliente**, el lado **servidor** y los **datos compartidos**. La correspondencia entre cada clase del diagrama y su archivo está en `docs/correspondencia-diagrama-codigo.md`.
```
app-go/
├── cmd/servidor/      # arranque del servidor
├── cmd/cliente/       # cliente de consola (menú) + metricas.csv
├── internal/
│   ├── modelo/        # Video y Usuario (datos compartidos)
│   ├── cliente/       # Cliente y la interfaz AccionesVideo (lado cliente)
│   ├── servidor/      # Servidor y Listado (lado servidor): rutas HTTP, permisos, reportes y sesión de la web
│   ├── auth/          # cliente del servicio FastAPI: valida la sesión de cada petición
│   ├── progreso/      # quién vio y completó cada video (datos/progreso.json)
│   ├── audit/         # registro de eventos (video.log)
│   ├── config/        # variables de entorno
│   ├── web/static/    # interfaz web (index.html, app.js, estilo.css), incrustada en el ejecutable
│   └── xlsx/          # generador de Excel (.xlsx) con formato, solo biblioteca estándar
├── docs/              # diagrama de clases (png, svg y .drawio editable) y correspondencia con el código
└── datos/videos/      # video de prueba capacitacion-1.mp4
```
`internal/` solo contiene paquetes con una tarea cada uno: lo privado de cada paquete (por ejemplo, los campos de `Servidor` y `Cliente`) no se usa desde fuera.

## Interfaz web
Con el servidor en marcha, abran **http://127.0.0.1:9000/** (o la IP/puerto que hayan configurado) en el navegador:
1. Inicien sesión (los administradores agregan el código de 6 dígitos de su app TOTP).
2. Verán la tabla de videos: **Ver** reproduce el video en la misma página, **Descargar** lo guarda, y se puede filtrar por categoría.
3. El administrador además ve el formulario **Subir video** y el botón **Eliminar**. Esos botones son solo comodidad: el servidor vuelve a comprobar el rol en cada petición.

La página no tiene frameworks ni recursos externos. El token se guarda en una cookie `HttpOnly` + `SameSite=Strict` (el JavaScript nunca lo ve), el contenido de los videos se inserta con `textContent` (sin riesgo de inyectar HTML) y la respuesta lleva `Content-Security-Policy`. Para accesibilidad (RNF-05) usa etiquetas de formulario, orden de tabulación natural, enlace "Saltar al contenido", mensajes anunciados a lectores de pantalla y foco visible.
**La contraseña solo viaja a FastAPI.** La página envía usuario, contraseña y código **directo** al servicio de autenticación (`AUTH_URL_PUBLICA`) y recibe un token. Al servidor de videos solo le entrega ese token (`POST /api/sesion`), que se valida contra FastAPI y se guarda en la cookie. Este servidor no tiene ninguna ruta que reciba contraseñas, y la prueba `TestCodigoDelServidorNoManejaContrasenas` lo comprueba revisando su código. El cliente de consola hace lo mismo: inicia sesión directo contra FastAPI.
Rutas de apoyo: `POST /api/sesion` (recibe el token), `POST /api/logout`, `GET /api/yo`.
Para que la página pueda hablar con FastAPI, el navegador debe poder llegar al puerto de FastAPI (8000) y FastAPI debe autorizar el origen de esta página (variable `AUTH_ORIGENES` en `auth-service`, por defecto `http://127.0.0.1:9000`).

## Rutas
| Ruta | Quién | Resultado |
|---|---|---|
| `GET /videos[?categoria=x]` | empleado o administrador | 200 y lista JSON |
| `GET /videos/{id}` | empleado o administrador | 200 y el video (admite `Range`) |
| `GET /videos/{id}/info` | empleado o administrador | 200 y metadatos |
| `GET /videos/{id}/descargar` | empleado o administrador | 200 con `Content-Disposition: attachment` |
| `POST /videos` (multipart: `archivo`, `titulo`, `categoria`, `descripcion`) | solo administrador | 201; empleado → 403; no es MP4 → 400; muy grande → 413 |
| `DELETE /videos/{id}` | solo administrador | 200; empleado → 403 |
| `POST /videos/{id}/completar` | solo empleado | 200 si ya vio el video; 400 si no lo empezó o aún no pasó su duración; **403 si es administrador** |
| `GET /reportes/capacitacion` | solo administrador | 200 y JSON: resumen, situación de cada empleado y de cada video |
| `GET /reportes/capacitacion.xlsx` | solo administrador | 200 y libro de Excel con formato (4 hojas) |
| `GET /reportes/capacitacion.csv` | solo administrador | 200 y datos sin formato (una fila por empleado y video) para análisis estadístico |
| `GET /media/...` | nadie (enlace directo) | 403 |

Además, `GET /videos` y `GET /videos/{id}/info` incluyen `peso_mb`, `duracion_seg` y `completado` / `completado_en` **del usuario que consulta**.

## Seguimiento de la capacitación
- **Empleado:** al terminar el video, la página avisa al servidor y la tarjeta pasa a «Capacitación completada» (con fecha). También ve su avance total («1 de 2 capacitaciones»).
- **Administrador:** puede ver y descargar los videos, pero **no se evalúa**: no ve «Pendiente/Completada», ni barra de avance, ni mensajes de felicitación; su visualización no se registra y `completar` le responde 403. Tampoco aparece en los reportes.
  El menú «Resultados» muestra, **empleado por empleado**, quién completó todo, quién está en progreso y quién aún no empieza (los pendientes primero), con filtros y qué video le falta a cada uno; también se puede ver «por video» con los nombres de cada grupo.
- **Reporte en Excel** (`Descargar reporte en Excel`): 4 hojas con formato. **Resumen** (cifras y resultados por video), **Por persona** (una fila por empleado y una columna por video, con colores: verde completó, amarillo en progreso, rojo pendiente), **Detalle** (empleado × video con fechas y tiempo hasta completar, con filtros) y **Pendientes** (lista corta para dar seguimiento). Los empleados y los pendientes salen de `GET /auth/usuarios` del servicio FastAPI (requiere la versión actual de `auth-service`); si no está disponible, el reporte funciona igual pero sin esa columna.
- **Cómo se decide que un video está «completado»:** el servidor registra cuándo el usuario empezó a verlo y solo acepta completarlo si desde entonces ya transcurrió al menos el 90 % de la duración real del video (leída de la cabecera del MP4). Así no basta con saltar al final del video ni con llamar al servidor sin verlo.
  **Limitación:** el sistema no puede comprobar que la persona estuviera mirando la pantalla; solo garantiza que pasó el tiempo y que el reproductor llegó al final. Para una verificación más fuerte habría que agregar preguntas al final del video.
- Los datos (`datos/progreso.json`, fechas de inicio y de finalización) sirven como fuente real para el análisis estadístico, por ejemplo el tiempo promedio hasta completar.

Sin sesión o con token inválido → 401. Servicio de autenticación caído → 503. El rol enviado por el cliente (`X-Rol`) se ignora y se registra como `ROL_ENVIADO_IGNORADO`.
Las subidas se validan: se comprueba la firma MP4 (`ftyp`), el tamaño máximo y la longitud de los metadatos. Los ids los genera el servidor y se validan (`^[a-z0-9-]{1,40}$`), lo que evita recorridos de ruta.

## Variables de entorno
| Variable | Por defecto | Uso |
|---|---|---|
| `AUTH_URL` | `http://127.0.0.1:8000` | URL del servicio FastAPI para el servidor (cierre de sesión) y para el cliente de consola |
| `AUTH_URL_PUBLICA` | igual que `AUTH_URL` | URL de FastAPI **tal como la ve el navegador**; la página inicia sesión contra esta dirección. En red real, la IP de FastAPI en su VLAN |
| `BIND_ADDR` | `127.0.0.1` | IP donde escucha el servidor. **En el despliegue entre sedes pongan la IP de su VLAN de servidores** |
| `PORT` | `9000` | Puerto del servidor |
| `DATA_DIR` | `datos` | Carpeta de videos y metadatos |
| `LOG_FILE` | `video.log` | Registro de eventos |
| `MAX_UPLOAD_MB` | `50` | Tamaño máximo de subida |
| `SERVIDOR_URL` | `http://127.0.0.1:9000` | Dónde está el servidor (cliente). **Cámbienla por la IP del servidor en la otra sede** |
| `DESCARGAS_DIR` | `descargas` | Carpeta donde el cliente de consola guarda los videos descargados |

## Usuarios de prueba
La base de usuarios (`auth.db`) no está en el repositorio, así que tras clonar hay que crear las cuentas una vez, en la carpeta `auth-service`:
```
pip install -r requirements.txt
python crear_usuario.py emp_prueba empleado
python crear_usuario.py admin_prueba administrador
```
| Usuario | Rol | Qué puede hacer |
|---|---|---|
| `emp_prueba` | empleado | Ver el listado, ver y descargar videos, registrar su avance |
| `admin_prueba` | administrador | Todo lo anterior salvo registrar avance, y además publicar y eliminar videos y ver los reportes |

La contraseña la elige quien crea la cuenta (mínimo 12 caracteres, se escribe sin verse) y no se guarda en el repositorio. Al crear `admin_prueba` el programa muestra un secreto TOTP: agréguenlo a una app autenticadora (Google Authenticator, Authy), porque al iniciar sesión el administrador debe escribir el código de 6 dígitos que muestra.

## Ejecutar (PowerShell)
1. Terminal 1, carpeta `auth-service`: `$env:AUTH_COOKIE_SECURE="0"; python -m uvicorn main:app --port 8000`
2. Terminal 2, carpeta `app-go`: `go run ./cmd/servidor`
   Para exponerlo en la red: `$env:BIND_ADDR="10.10.X.Y"; go run ./cmd/servidor`
3. Terminal 3, carpeta `app-go` (puede ser otra máquina): `$env:SERVIDOR_URL="http://10.10.X.Y:9000"; $env:AUTH_URL="http://10.10.A.B:8000"; go run ./cmd/cliente`
   El cliente pide usuario, contraseña y, si es administrador, el código TOTP. En el cliente de consola **la contraseña se ve al escribirla** (la biblioteca estándar de Go no puede ocultarla); la interfaz web sí la oculta.

**Ejemplo en dos equipos (el de la Fase 4).** Equipo A (192.168.100.7) ejecuta FastAPI y el servidor; Equipo B (192.168.100.5) ejecuta el cliente. Cambien las IP por las de su red:
```
# Equipo A, carpeta auth-service
python -m uvicorn main:app --host 192.168.100.7 --port 8000
# Equipo A, carpeta app-go
$env:BIND_ADDR="192.168.100.7"; $env:AUTH_URL="http://192.168.100.7:8000"; go run ./cmd/servidor
# Equipo B, carpeta app-go
$env:SERVIDOR_URL="http://192.168.100.7:9000"; $env:AUTH_URL="http://192.168.100.7:8000"; go run ./cmd/cliente
```

El cliente guarda en `metricas.csv` (`fecha,operacion,codigo,ms`) el tiempo de cada operación; es la fuente de los tiempos medidos para RNF-01 y para el análisis estadístico.
El token solo vive en memoria; al salir se invalida con `/auth/logout`.

## Pruebas
```
go test ./...
```
Cubren: que el servidor no maneja contraseñas (ruta eliminada y código revisado), la sesión web con token (válido, falso, no-JSON, servicio caído), el seguimiento (ver, completar, rechazo por saltar el video, reportes, CSV, duración del MP4), la web (índice, cabeceras, cookie segura, login fallido, servicio caído, logout), 401 sin sesión, 403 a empleado, rol enviado por el cliente ignorado, ciclo subir→listar→ver→descargar→eliminar, subida inválida (no MP4, sin título, muy grande), id inválido, enlace directo, falla cerrada si cae la autenticación y persistencia de metadatos.

## Eventos en `video.log`
`VIDEO_COMPLETADO`, `VIDEO_COMPLETAR_RECHAZADO`, `REPORTE_CONSULTADO`, `VIDEO_LISTADO`, `VIDEO_CONSULTA`, `VIDEO_DESCARGA`, `VIDEO_SUBIDA`, `VIDEO_ELIMINADO`, `VIDEO_NO_ENCONTRADO`, `VIDEO_SUBIDA_RECHAZADA`, `ACCESO_DENEGADO`, `ROL_ENVIADO_IGNORADO`. Nunca se registran contraseñas ni tokens.

## Autores, licencia y créditos
**Autores (Grupo 1, UIDE, Ingeniería en Sistemas de la Información):** Nicolás Villacrés, Isaak Romero y Henry Quijia. Docente: Ing. María del Carmen Salazar Torres.

**Licencia:** MIT (archivo [`LICENSE`](../LICENSE) en la raíz del repositorio).

**Librerías.**
- Servidor y cliente (`app-go`): solo la biblioteca estándar de Go; no hay dependencias externas (`go.mod` no lista ninguna).
- Servicio de autenticación (`auth-service`, Python): FastAPI, Uvicorn, argon2-cffi (hash de contraseñas), PyOTP (código TOTP), PyJWT (tokens) y cryptography (cifrado del secreto TOTP). Para las pruebas: pytest y httpx. Las versiones mínimas están en `auth-service/requirements.txt`.
- Diagramas: draw.io (clases) y Mermaid (secuencia).

**Uso de IA.** Usamos Claude como guía y apoyo para realizar el trabajo: para orientarnos, resolver dudas y revisar ideas, y también para escribir algunas partes del código. El equipo probó y revisó el programa, pero somos estudiantes  y no conocemos a profundidad estos temas, así que puede tener errores o mejoras pendientes.

## Fase 4
El informe de la Fase 4 está en [`docs/Fase4_POO_Grupo1.pdf`](../docs/Fase4_POO_Grupo1.pdf). Contiene:
- Respuesta a las observaciones de las Fases 1, 2 y 3.
- Cambios al programar respecto al diseño y diagrama de clases corregido.
- Ejecución en dos equipos.
- Resultados de las pruebas funcionales y de autenticación.
- Mediciones de los requisitos no funcionales (RNF-01 a RNF-07).
- Ejecución en un equipo limpio y bitácora de un punto crítico.
