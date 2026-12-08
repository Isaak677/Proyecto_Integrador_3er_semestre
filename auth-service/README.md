# Servicio de autenticación (FastAPI) — Fase 3

Implementa los controles C-01, C-02, C-03, C-07, C-10, C-11 y C-12 de la Fase 2.
El servidor Go consulta `POST /auth/validar` en cada solicitud protegida: **quien valida la sesión es este servicio**.

## 1. Instalar y ejecutar
```bash
python -m venv venv && source venv/bin/activate        # Windows: venv\Scripts\activate
pip install -r requirements.txt
uvicorn main:app --port 8000                           # prueba local sin HTTPS: AUTH_COOKIE_SECURE=0 uvicorn main:app --port 8000
```
Se crean solos `auth.db` (usuarios), `auth.log` (registro de eventos) y `claves.json` (clave de firma y clave AES del TOTP).
Los tres están en `.gitignore`: **no los suban al repositorio**.

## 2. Crear cuentas (Figura 1)
```bash
python crear_usuario.py emp_prueba empleado
python crear_usuario.py admin_prueba administrador     # muestra el secreto TOTP: agréguenlo a una app autenticadora
```
La contraseña se escribe sin verse (mínimo 12 caracteres). Nunca la pongan en la línea de comandos ni en capturas.

## 3. Ejecutar las pruebas automáticas (39: PS-xx en `test_seguridad.py`, administración en `test_administracion.py` y la revisión de seguridad H-01…H-13 en `test_endurecimiento.py`)
```bash
pytest -v
```
Cada prueba lleva en el nombre su código (PS-01 … PS-18). **Captura la pantalla del resultado**: es evidencia de las Tablas 4 y 5.

## 4. Qué capturar para cada figura (Nicolás, Figuras 1 a 7)
| Figura | Prueba | Comando (con el servidor en marcha) |
|---|---|---|
| 1 | Registro | `python crear_usuario.py emp_prueba empleado` (salida «Cuenta creada») |
| 2 | PS-17 | `python crear_usuario.py otro_emp empleado` y escribe `corta123` → error de 12 caracteres |
| 3 | PS-01 | `curl -i -X POST localhost:8000/auth/login -H "Content-Type: application/json" -d "{\"usuario\":\"emp_prueba\",\"clave\":\"LA_CLAVE_DE_PRUEBA\"}"` |
| 4 | PS-02 | el mismo comando con una clave incorrecta → `Credenciales inválidas` |
| 5 | PS-03 | repetir el comando incorrecto 5 veces y un sexto con la clave correcta → 423; luego `cat auth.log` |
| 6 | PS-12 | login de `admin_prueba` con clave correcta y `"codigo":"000000"` → 401 |
| 7 | PS-13 | login de `admin_prueba` con clave y el código vigente de la app autenticadora → 200 |

(En Windows PowerShell usen `curl.exe` o Postman; el cuerpo JSON es el mismo.)

## 5. Endpoints
| Ruta | Qué hace |
|---|---|
| `POST /auth/login` `{usuario, clave, codigo?}` | 200 `{token, rol, vence}` + cookie · 401 genérico · 423 cuenta bloqueada |
| `POST /auth/validar` `{token}` | 200 `{usuario, rol, vigente, reautenticado}` · 401 `{motivo: vencida\|invalida}` (renueva los 30 min) |
| `POST /auth/logout` | invalida el token |
| `POST /auth/reautenticar` `{clave}` | reingreso de contraseña para acciones críticas (vale 5 min) |
| `POST /auth/usuarios` | solo administrador crea cuentas |
| `PUT /auth/usuarios/{u}/rol` | solo administrador y con reingreso reciente; invalida los tokens de ese usuario |
| `POST /auth/clave` | cambia la contraseña e invalida todos los tokens |
| `GET /auth/yo` | datos de la sesión actual (usuario, rol, reautenticado) |
| `GET /auth/usuarios` | solo administrador: lista cuentas (sin hashes ni secretos) |
| `POST /auth/usuarios/{u}/desbloquear` | solo administrador y con reingreso reciente: levanta el bloqueo |
| `DELETE /auth/usuarios/{u}` | solo administrador y con reingreso reciente; no permite borrarse ni dejar al sistema sin administrador |
| `POST /auth/registro` `{usuario, clave}` | autorregistro de **empleados**; apagado por defecto (`AUTH_REGISTRO_ABIERTO=1` para activarlo); nunca crea administradores |
| `GET /salud` | `{"estado":"ok"}` si el servicio y su base funcionan: úsenlo para medir disponibilidad (RNF-02) |

Token en `Authorization: Bearer <token>` o en la cookie `sesion` (HttpOnly, Secure, SameSite=Strict).

## 6. Ejecutar entre sedes (red real)
Por defecto uvicorn escucha solo en `127.0.0.1`. Para que el servidor Go y los clientes de la otra sede lleguen al servicio, escuchen en la IP de la VLAN de servidores y abran solo ese puerto en el firewall (solo desde las VLAN autorizadas):
```bash
uvicorn main:app --host 10.10.X.Y --port 8000 --ssl-keyfile key.pem --ssl-certfile cert.pem
```
Con TLS dejen `AUTH_COOKIE_SECURE` sin tocar. Sin TLS (solo laboratorio) usen `AUTH_COOKIE_SECURE=0`. Comprobación de disponibilidad: `curl http://10.10.X.Y:8000/salud`.
Variables opcionales: `AUTH_DB`, `AUTH_LOG`, `AUTH_KEYS`, `AUTH_JWT_SECRET` + `AUTH_TOTP_KEY` (clave en base64 de 32 bytes), `AUTH_COMUNES`, `AUTH_REGISTRO_ABIERTO`, `AUTH_DOCS=0` (apaga `/docs` y `/openapi.json`; recomendado fuera del laboratorio), `AUTH_ORIGENES` (páginas autorizadas a iniciar sesión desde el navegador; por defecto `http://127.0.0.1:9000`; en red real, la dirección de la web de videos; `*` se ignora). Hay un ejemplo completo en `.env.example`.
Si define `AUTH_JWT_SECRET` y `AUTH_TOTP_KEY`, deben definirse **las dos**: el secreto JWT de 32+ caracteres y la clave AES de exactamente 32 bytes en base64 (el servicio no arranca con claves débiles o incompletas). Generar una clave AES: `python -c "import os,base64;print(base64.b64encode(os.urandom(32)).decode())"`.

## 7. Revisión de seguridad
Los hallazgos corregidos, su impacto y cómo se comprobó cada uno están en **`REVISION_SEGURIDAD.md`**. Resumen de límites que el servicio aplica ahora: usuario hasta 64 caracteres, contraseña hasta 128, cuerpo de la solicitud hasta 16 KB (413 si lo supera), máximo 4 operaciones Argon2 a la vez, y reingreso de contraseña para crear administradores. Los errores de validación devuelven 422 con un mensaje genérico (no repiten lo recibido).

## 8. Lo que NO cubre este servicio (queda para el servidor Go y la red)
- **C-04, C-05, C-06** (permisos por rol y protección de videos): los aplica el servidor Go llamando a `/auth/validar` y usando el `rol` que responde.
- **C-08** (firewall/VLAN) y **C-09** (HTTPS/TLS): para TLS en local, genere un certificado de prueba y use
  `uvicorn main:app --port 8000 --ssl-keyfile key.pem --ssl-certfile cert.pem`.
- Lista de contraseñas comunes: incluye una básica. Para una mayor, pongan un archivo `comunes.txt` (una por línea) junto a `main.py`.
