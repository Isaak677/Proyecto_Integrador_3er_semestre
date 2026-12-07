# Revisión de seguridad del servicio de autenticación

Alcance: `main.py` y `crear_usuario.py` (FastAPI). Criterios: mínimo privilegio, validación de entradas, protección de sesiones y credenciales, exposición de datos, inyección en el registro, denegación de servicio y configuraciones inseguras por defecto.
Método: lectura completa del código, una prueba automática por hallazgo que **falla con el código original y pasa con el corregido** (`tests/test_endurecimiento.py`), y una prueba real con 40 intentos simultáneos contra un servidor en ejecución.
Resultado: 39 pruebas pasan (23 previas + 16 nuevas), y la integración con el servidor Go y la web se verificó de extremo a extremo.

## Hallazgos corregidos

| ID | Gravedad | Hallazgo | Corrección | Prueba |
|---|---|---|---|---|
| H-01 | Alta | **Los intentos fallidos simultáneos se perdían.** El contador se leía, se sumaba 1 y se escribía; varios intentos a la vez escribían el mismo valor y la cuenta no se bloqueaba. Con 40 intentos en paralelo la cuenta quedó sin bloquear. | Suma atómica en SQL (`fallos=fallos+1`). Con la misma prueba, la cuenta queda bloqueada. | `test_H01` + prueba en vivo |
| H-02 | Alta | **Fuerza bruta con un token robado.** `/auth/reautenticar` y `/auth/clave` aceptaban contraseñas incorrectas sin límite ni bloqueo. | Cuentan como fallos y bloquean la cuenta a los 5 (423). | `test_H02` (2) |
| H-03 | Alta | **Un administrador sin reingreso de contraseña podía crear otro administrador** (puerta trasera persistente con un token robado), mientras que cambiar un rol sí lo exigía. | Crear un administrador exige reingreso reciente. Crear empleados no cambia. | `test_H03` |
| H-04 | Media | Se podía quitar el rol al último administrador y dejar el sistema sin administradores. | Se rechaza (400), igual que ya ocurría al eliminarlo. | `test_H04` |
| H-05 | Media | **Entradas sin tamaño máximo.** Una contraseña o cuerpo enorme obligaba a Argon2 y al servidor a trabajar de más, y los errores 422 devolvían lo recibido. | Máximos por campo (usuario 64, contraseña 128, token 2048), cuerpo máximo de 16 KB (413) y mensaje 422 genérico sin eco. | `test_H05` (2) |
| H-06 | Media | **Inyección en el registro.** Un nombre de usuario con saltos de línea podía falsificar líneas de `auth.log` (por ejemplo, un `LOGIN_OK` falso). | Los valores escritos por el usuario se limpian antes de registrarlos; el nombre del objetivo ya no se registra antes de verificarlo. | `test_H06` |
| H-07 | Media | Un código TOTP podía usarse dos veces si dos ingresos llegaban a la vez (se comprobaba y luego se anotaba). | Comprobación y anotación en una sola operación atómica. | `test_H07` |
| H-08 | Baja | Las respuestas (que incluyen tokens) no indicaban que no deben guardarse en caché. | Cabeceras `Cache-Control: no-store` y `X-Content-Type-Options: nosniff` en todas las respuestas. | `test_H08` |
| H-09 | Media | **Claves débiles o incompletas se aceptaban en silencio:** secreto JWT corto, clave AES de tamaño incorrecto, o solo una de las dos variables definida (se ignoraba y se usaba `claves.json`). `claves.json` se creaba legible por otros usuarios un instante antes de restringirse. | Validación al arrancar (el servicio no inicia con claves inválidas); `claves.json` se crea ya con permisos 600; `auth.db` y `auth.log` también quedan 600 al crearse (en Windows los permisos POSIX no aplican). | `test_H09` (2) |
| H-10 | Baja | `/docs`, `/redoc` y `/openapi.json` siempre expuestos. | `AUTH_DOCS=0` los apaga (sigue activado por defecto para el laboratorio); `/redoc` se eliminó porque no se usa. | `test_H10` |
| H-11 | Media | Cualquier visitante sin sesión podía forzar muchas operaciones Argon2 (~64 MiB cada una) y agotar la memoria de un equipo pequeño. | Máximo 4 operaciones Argon2 a la vez (`MAX_HASH_SIMULTANEOS`). | revisión + integración |
| H-13 | Diseño | La web de videos reenviaba la contraseña a este servicio a través de su servidor Go. | La página inicia sesión **directo** contra este servicio (CORS limitado a `AUTH_ORIGENES`, solo `POST` y `Content-Type`, sin cookies entre sitios, sin comodín `*`); el servidor Go solo recibe el token. | `test_H13` (3) |
| H-12 | Mantenimiento | Lógica duplicada (comprobación de administrador, reingreso, último administrador, bloqueo). | Unificada en `_admin`, `reautenticado`, `_es_ultimo_admin` y `_bloqueo`. | las 36 pruebas |

## Riesgos que se mantienen (decisión consciente)

1. **Enumeración de usuarios por bloqueo.** El mensaje 423 solo aparece si la cuenta existe y está bloqueada, así que revela que existe. Se mantiene porque la Fase 2 define ese comportamiento (C-02) y el usuario legítimo necesita saber por qué no entra. Declárenlo como riesgo aceptado.
2. **Bloqueo de cuentas como arma.** Cualquiera puede bloquear la cuenta de otro adivinando mal 5 veces (bloqueo de 15 min). Es el costo habitual de este control; el administrador puede desbloquear con `POST /auth/usuarios/{u}/desbloquear`.
3. **Ráfagas simultáneas.** Intentos que ya están en vuelo cuando se bloquea la cuenta se siguen evaluando (en la prueba, 40). El bloqueo se aplica al terminar la ráfaga, pero no se evita esa ráfaga inicial. Mitigación recomendada en la red: limitar solicitudes por IP hacia el puerto 8000 en el firewall (OpenWrt).
4. **Rociado de contraseñas.** El bloqueo es por cuenta; probar una contraseña común contra muchas cuentas no se detecta. Mismo mitigante: limitar por IP en el firewall, y la política de contraseñas ya rechaza las más comunes.
5. **Límite de cuerpo por cabecera.** El tope de 16 KB usa `Content-Length`; las solicitudes sin esa cabecera (transferencia fragmentada) no se limitan aquí. Si se publica detrás de un proxy, configure también el límite allí.
6. **Sin HTTPS por defecto en el laboratorio.** `AUTH_COOKIE_SECURE=0` es solo para pruebas locales; entre sedes debe usarse TLS (ver sección 6 del README).
7. **Un solo inicio de sesión vigente por usuario.** Iniciar sesión en otro dispositivo cierra la sesión anterior (decisión de diseño, C-07).

## Cómo reproducir la verificación
```
pytest -v tests/test_endurecimiento.py
```
Cada prueba lleva en su nombre el código del hallazgo (H-01 … H-10).
