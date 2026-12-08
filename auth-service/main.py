# -*- coding: utf-8 -*-
"""
Servicio de autenticación (FastAPI) - Proyecto Integrador, Fase 3.

Controles que implementa (numeración de la Fase 2):
  C-01 validación de credenciales con mensaje genérico      (RF-SEC-01)
  C-02 bloqueo de 15 min tras 5 fallos consecutivos          (RF-SEC-01)
  C-03 contraseñas con Argon2id (hash con sal)               (RF-SEC-02)
  C-07 sesiones: token firmado, nuevo en cada login, vence   (RF-SEC-06)
  C-10 segundo factor TOTP para administradores              (RF-SEC-08)
  C-11 reglas de contraseña (mínimo 12, no comunes)          (RF-SEC-01)
  C-12 cierre de sesión, invalidación y reingreso de clave   (RF-SEC-06)
  Administración: listar, desbloquear y eliminar cuentas (con reingreso de clave), registro
  opcional de empleados (AUTH_REGISTRO_ABIERTO=1) y GET /salud para medir disponibilidad.
El servidor Go consulta POST /auth/validar en cada solicitud protegida.
"""
import base64
import hmac
import json
import logging
import os
import re
import secrets
import sqlite3
import threading
import time
import uuid
from contextlib import asynccontextmanager, contextmanager
from functools import lru_cache
from pathlib import Path
from typing import Annotated

import jwt
import pyotp
from argon2 import PasswordHasher
from argon2.exceptions import InvalidHashError, VerificationError
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from fastapi import FastAPI, Header, Request
from fastapi import Path as RutaApi
from fastapi.exceptions import RequestValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field

# ----------------------------------------------------------------- parámetros (Fase 2)
MAX_FALLOS = 5                 # intentos fallidos consecutivos
BLOQUEO_SEG = 15 * 60          # bloqueo de la cuenta
INACTIVIDAD_SEG = 30 * 60      # la sesión vence tras 30 min sin actividad
MAX_SESION_SEG = 8 * 3600      # y como máximo a las 8 horas
REAUTH_SEG = 5 * 60            # validez de un reingreso de contraseña
MAX_CUERPO = 16 * 1024         # tamaño máximo de una solicitud (bytes)
MAX_HASH_SIMULTANEOS = 4       # Argon2 usa ~64 MiB por operación: se limitan las simultáneas
ROLES = ("administrador", "empleado")
GENERICO = "Credenciales inválidas"      # no dice si falló el usuario o la contraseña
COOKIE_SECURE = os.environ.get("AUTH_COOKIE_SECURE", "1") != "0"

log = logging.getLogger("auth")
log.setLevel(logging.INFO)


def limpio(valor, largo=32) -> str:
    """Texto seguro para el registro: sin saltos de línea ni caracteres de control (no se pueden falsificar líneas)."""
    return re.sub(r"[^\w.@-]", "?", str(valor)[:largo])


def solo_dueno(ruta):
    """Deja el archivo legible solo por quien ejecuta el servicio (en Windows no tiene efecto)."""
    try:
        os.chmod(ruta, 0o600)
    except OSError:
        pass


def configurar_log():
    """Escribe el registro de eventos en auth.log (nunca contiene contraseñas)."""
    if not any(isinstance(h, logging.FileHandler) for h in log.handlers):
        fh = logging.FileHandler(os.environ.get("AUTH_LOG", "auth.log"), encoding="utf-8")
        fh.setFormatter(logging.Formatter("%(asctime)s %(levelname)s %(message)s"))
        log.addHandler(fh)
        solo_dueno(fh.baseFilename)


def ahora() -> float:
    """Reloj del servicio (las pruebas lo reemplazan para simular el paso del tiempo)."""
    return time.time()


# ----------------------------------------------------------------- base de datos (SQLite)
SCHEMA = """
CREATE TABLE IF NOT EXISTS usuarios (
    usuario TEXT PRIMARY KEY,
    hash TEXT NOT NULL,                 -- Argon2id con sal: la contraseña nunca se guarda
    rol TEXT NOT NULL,
    totp_cifrado BLOB,                  -- secreto TOTP cifrado con AES-256-GCM
    fallos INTEGER NOT NULL DEFAULT 0,
    bloqueado_hasta REAL NOT NULL DEFAULT 0,
    ultimo_paso_totp INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sesiones (
    jti TEXT PRIMARY KEY,
    usuario TEXT NOT NULL,
    creada REAL NOT NULL,
    ultima REAL NOT NULL,
    reauth REAL NOT NULL DEFAULT 0,
    revocada INTEGER NOT NULL DEFAULT 0
);
"""


def db_path() -> str:
    return os.environ.get("AUTH_DB", "auth.db")


@contextmanager
def db():
    nueva = not os.path.exists(db_path())
    con = sqlite3.connect(db_path())
    con.row_factory = sqlite3.Row
    con.executescript(SCHEMA)
    if nueva:
        solo_dueno(db_path())
    try:
        yield con
        con.commit()
    finally:
        con.close()


# ----------------------------------------------------------------- claves (fuera de la base de datos)
def _validar_claves(secreto: str, totp_b64: str):
    """El secreto de firma necesita 32+ caracteres y la clave AES-256 exactamente 32 bytes (base64)."""
    try:
        clave_aes = base64.b64decode(totp_b64, validate=True)
    except ValueError:
        raise RuntimeError("AUTH_TOTP_KEY no es base64 válido.")
    if len(secreto) < 32 or len(clave_aes) != 32:
        raise RuntimeError("Claves débiles: el secreto JWT necesita 32+ caracteres y la clave AES exactamente 32 bytes.")
    return secreto, clave_aes


@lru_cache
def claves():
    """Clave de firma de tokens y clave AES-256 del TOTP. Vienen del entorno o de claves.json."""
    s, k = os.environ.get("AUTH_JWT_SECRET"), os.environ.get("AUTH_TOTP_KEY")
    if bool(s) != bool(k):
        raise RuntimeError("Defina AUTH_JWT_SECRET y AUTH_TOTP_KEY juntas, o ninguna (se usará claves.json).")
    if s:
        return _validar_claves(s, k)
    ruta = Path(os.environ.get("AUTH_KEYS", "claves.json"))
    if not ruta.exists():
        d = {"jwt_secret": secrets.token_urlsafe(48), "totp_key": base64.b64encode(os.urandom(32)).decode()}
        fd = os.open(ruta, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)      # se crea ya con permisos privados
        with os.fdopen(fd, "w") as f:
            json.dump(d, f)
    d = json.loads(ruta.read_text())
    return _validar_claves(d["jwt_secret"], d["totp_key"])


def cifrar(dato: bytes) -> bytes:
    nonce = os.urandom(12)
    return nonce + AESGCM(claves()[1]).encrypt(nonce, dato, None)


def descifrar(dato: bytes) -> bytes:
    return AESGCM(claves()[1]).decrypt(dato[:12], dato[12:], None)


# ----------------------------------------------------------------- contraseñas (C-03, C-11)
_ph = PasswordHasher()                      # Argon2id con sal aleatoria
_CPU = threading.BoundedSemaphore(MAX_HASH_SIMULTANEOS)


def hashear(clave: str) -> str:
    with _CPU:
        return _ph.hash(clave)


_DUMMY = hashear(secrets.token_urlsafe(16))  # para igualar el tiempo cuando el usuario no existe

COMUNES_BASE = {
    "password1234", "password12345", "contrasena1234", "contrasena12345", "123456789012",
    "1234567890123", "qwertyuiop12", "qwertyuiop123", "administrador", "administrador1",
    "iloveyou1234", "welcome12345", "letmein123456", "abcdefghijkl", "capacitacion1",
    "capacitaciones", "123456789abc", "passwordpassword", "contraseñacontraseña", "000000000000",
}


@lru_cache
def comunes() -> set:
    """Lista de contraseñas comunes. Para una lista más grande, poner un archivo comunes.txt."""
    ruta = Path(os.environ.get("AUTH_COMUNES", "comunes.txt"))
    extra = set(ruta.read_text(encoding="utf-8").lower().split()) if ruta.exists() else set()
    return COMUNES_BASE | extra


def validar_politica(clave: str):
    if len(clave) < 12:
        return "La contraseña debe tener al menos 12 caracteres."
    if len(clave) > 128:
        return "La contraseña no puede tener más de 128 caracteres."
    if clave.lower() in comunes():
        return "La contraseña es demasiado común. Elija otra."
    return None


def verificar_clave(hash_guardado: str, clave: str) -> bool:
    try:
        with _CPU:
            return _ph.verify(hash_guardado, clave)
    except (VerificationError, InvalidHashError):
        return False


# ----------------------------------------------------------------- usuarios
class CuentaError(Exception):
    def __init__(self, estado, mensaje):
        self.estado, self.mensaje = estado, mensaje


def crear_usuario(usuario: str, clave: str, rol: str) -> dict:
    """Crea una cuenta. La contraseña se guarda solo como hash Argon2id; el administrador recibe su TOTP."""
    if not re.fullmatch(r"[A-Za-z0-9._-]{3,32}", usuario or ""):
        raise CuentaError(400, "El usuario debe tener de 3 a 32 caracteres (letras, números, punto, guion).")
    if rol not in ROLES:
        raise CuentaError(400, "Rol no válido.")
    motivo = validar_politica(clave)
    if motivo:
        raise CuentaError(400, motivo)
    secreto = pyotp.random_base32() if rol == "administrador" else None
    try:
        with db() as con:
            con.execute("INSERT INTO usuarios(usuario,hash,rol,totp_cifrado) VALUES(?,?,?,?)",
                        (usuario, hashear(clave), rol, cifrar(secreto.encode()) if secreto else None))
    except sqlite3.IntegrityError:
        raise CuentaError(409, "Ese usuario ya existe.")
    log.info("USUARIO_CREADO usuario=%s rol=%s", usuario, rol)
    salida = {"usuario": usuario, "rol": rol}
    if secreto:
        salida["totp_secreto"] = secreto
        salida["totp_uri"] = pyotp.TOTP(secreto).provisioning_uri(name=usuario, issuer_name="Capacitaciones")
    return salida


# ----------------------------------------------------------------- segundo factor (C-10)
def verificar_totp(secreto: str, codigo: str, ultimo_paso: int):
    """Devuelve el paso de tiempo aceptado, o None si el código es incorrecto, vencido o ya usado."""
    if not codigo or not re.fullmatch(r"\d{6}", codigo):
        return None
    totp, actual = pyotp.TOTP(secreto), int(ahora() // 30)
    for paso in (actual - 1, actual, actual + 1):
        if hmac.compare_digest(totp.at(paso * 30), codigo):
            return paso if paso > ultimo_paso else None      # un código solo se usa una vez
    return None


def _usar_paso_totp(con, usuario: str, paso: int) -> bool:
    """Marca el paso como usado. Devuelve False si otro ingreso simultáneo ya lo usó (cada código sirve una vez)."""
    cur = con.execute("UPDATE usuarios SET ultimo_paso_totp=? WHERE usuario=? AND ultimo_paso_totp<?", (paso, usuario, paso))
    return cur.rowcount == 1


# ----------------------------------------------------------------- sesiones (C-07, C-12)
class SesionError(Exception):
    def __init__(self, motivo):
        self.motivo = motivo


def emitir_sesion(con, usuario: str):
    now, jti = ahora(), uuid.uuid4().hex
    # un inicio de sesión nuevo invalida los tokens anteriores
    con.execute("UPDATE sesiones SET revocada=1 WHERE usuario=? AND revocada=0", (usuario,))
    con.execute("INSERT INTO sesiones(jti,usuario,creada,ultima) VALUES(?,?,?,?)", (jti, usuario, now, now))
    expira = int(now + MAX_SESION_SEG)
    token = jwt.encode({"sub": usuario, "jti": jti, "iat": int(now), "exp": expira}, claves()[0], algorithm="HS256")
    return token, expira


def verificar_token(con, token, renovar=True):
    """Valida firma, que no esté revocado y que no haya vencido. El rol sale de la base de datos."""
    if not token:
        raise SesionError("invalida")
    try:
        datos = jwt.decode(token, claves()[0], algorithms=["HS256"], options={"verify_exp": False, "verify_iat": False, "verify_nbf": False})   # el vencimiento se controla con ahora()
    except jwt.PyJWTError:
        raise SesionError("invalida")
    ses = con.execute("SELECT * FROM sesiones WHERE jti=?", (datos.get("jti"),)).fetchone()
    if ses is None or ses["revocada"]:
        raise SesionError("invalida")
    now = ahora()
    if now - ses["creada"] > MAX_SESION_SEG or now - ses["ultima"] > INACTIVIDAD_SEG:
        raise SesionError("vencida")
    u = con.execute("SELECT rol FROM usuarios WHERE usuario=?", (ses["usuario"],)).fetchone()
    if u is None:
        raise SesionError("invalida")
    if renovar:                                   # cada validación correcta renueva la inactividad
        con.execute("UPDATE sesiones SET ultima=? WHERE jti=?", (now, ses["jti"]))
    return ses, u["rol"]


def extraer_token(request: Request, authorization):
    if authorization and authorization.lower().startswith("bearer "):
        return authorization[7:].strip()
    return request.cookies.get("sesion")


# ----------------------------------------------------------------- API
@asynccontextmanager
async def _vida(_):
    configurar_log()
    yield


DOCS = os.environ.get("AUTH_DOCS", "1") != "0"      # en producción: AUTH_DOCS=0
app = FastAPI(title="Servicio de autenticación", version="1.0", lifespan=_vida,
              docs_url="/docs" if DOCS else None, openapi_url="/openapi.json" if DOCS else None, redoc_url=None)


def error(estado: int, mensaje: str, **extra):
    return JSONResponse({"detalle": mensaje, **extra}, status_code=estado)


@app.middleware("http")
async def cabeceras_y_limite(request: Request, call_next):
    """Rechaza cuerpos enormes y evita que se guarden en caché respuestas con tokens."""
    largo = request.headers.get("content-length", "")
    if largo.isdigit() and int(largo) > MAX_CUERPO:
        resp = error(413, "Solicitud demasiado grande.")
    else:
        resp = await call_next(request)
    resp.headers["Cache-Control"] = "no-store"
    resp.headers["X-Content-Type-Options"] = "nosniff"
    return resp


def origenes_permitidos() -> list[str]:
    """Páginas autorizadas a iniciar sesión desde el navegador (CORS). Nunca se acepta «*»."""
    crudo = os.environ.get("AUTH_ORIGENES", "http://127.0.0.1:9000,http://localhost:9000")
    return [o.strip().rstrip("/") for o in crudo.split(",") if o.strip() and o.strip() != "*"]


@app.exception_handler(RequestValidationError)
def _validacion_error(_, e: RequestValidationError):
    return error(422, "Solicitud inválida: revise los datos enviados.")      # sin repetir lo recibido


# La contraseña viaja del navegador directo a este servicio. Sin cookies entre sitios: solo POST y solo JSON.
app.add_middleware(CORSMiddleware, allow_origins=origenes_permitidos(), allow_methods=["POST"],
                   allow_headers=["Content-Type"], allow_credentials=False, max_age=600)


@app.exception_handler(SesionError)
def _sesion_error(_, e: SesionError):
    msg = "Sesión vencida, inicie sesión de nuevo" if e.motivo == "vencida" else "No autorizado"
    return error(401, msg, vigente=False, motivo=e.motivo)


@app.exception_handler(CuentaError)
def _cuenta_error(_, e: CuentaError):
    return error(e.estado, e.mensaje)


Usuario = Annotated[str, Field(max_length=64)]       # tamaños máximos: limitan el trabajo y el eco de datos
Clave = Annotated[str, Field(max_length=128)]


class LoginIn(BaseModel):
    usuario: Usuario
    clave: Clave
    codigo: str | None = Field(default=None, max_length=16)       # código TOTP (solo administradores)


class TokenIn(BaseModel):
    token: str = Field(max_length=2048)


class NuevoUsuarioIn(BaseModel):
    usuario: Usuario
    clave: Clave
    rol: str = Field(max_length=32)


class RolIn(BaseModel):
    rol: str = Field(max_length=32)


class ClaveIn(BaseModel):
    clave_actual: Clave
    clave_nueva: Clave


class ReauthIn(BaseModel):
    clave: Clave


class RegistroIn(BaseModel):
    usuario: Usuario
    clave: Clave


# ----------------------------------------------------------------- ayudas comunes
def reautenticado(ses) -> bool:
    """¿La sesión reingresó la contraseña hace poco?"""
    return ses["reauth"] > 0 and ahora() - ses["reauth"] <= REAUTH_SEG


def _admin(con, request, authorization, accion, exigir_reauth=False):
    """Exige sesión de administrador (y, en acciones críticas, un reingreso reciente de la contraseña)."""
    ses, rol = verificar_token(con, extraer_token(request, authorization))
    if rol != "administrador":
        log.warning("ACCESO_DENEGADO usuario=%s accion=%s", ses["usuario"], accion)
        raise CuentaError(403, "Prohibido")
    if exigir_reauth and not reautenticado(ses):
        raise CuentaError(403, "Reingrese su contraseña para continuar.")
    return ses


def _es_ultimo_admin(con) -> bool:
    return con.execute("SELECT COUNT(*) FROM usuarios WHERE rol='administrador'").fetchone()[0] <= 1


def _bloqueo(fila):
    """Respuesta 423 si la cuenta está bloqueada (aunque la clave sea correcta); None si no lo está."""
    if fila["bloqueado_hasta"] > ahora():
        log.warning("LOGIN_BLOQUEADO usuario=%s", fila["usuario"])
        return error(423, "Cuenta bloqueada temporalmente. Intente más tarde.")
    return None


def _fallo(con, fila, motivo):
    """Suma un fallo de forma atómica (intentos en paralelo no se pierden) y bloquea al llegar al límite."""
    con.execute("UPDATE usuarios SET fallos=fallos+1 WHERE usuario=?", (fila["usuario"],))
    n = con.execute("SELECT fallos FROM usuarios WHERE usuario=?", (fila["usuario"],)).fetchone()[0]
    if n >= MAX_FALLOS:
        con.execute("UPDATE usuarios SET fallos=0, bloqueado_hasta=? WHERE usuario=?", (ahora() + BLOQUEO_SEG, fila["usuario"]))
        log.warning("CUENTA_BLOQUEADA usuario=%s minutos=%d", fila["usuario"], BLOQUEO_SEG // 60)
    log.info("LOGIN_FALLIDO usuario=%s motivo=%s intento=%d", fila["usuario"], motivo, n)


@app.post("/auth/login")
def login(datos: LoginIn):
    with db() as con:
        fila = con.execute("SELECT * FROM usuarios WHERE usuario=?", (datos.usuario,)).fetchone()
        if fila is None:
            verificar_clave(_DUMMY, datos.clave)                      # mismo tiempo que un usuario real
            log.info("LOGIN_FALLIDO usuario=%s motivo=usuario_inexistente", limpio(datos.usuario))
            return error(401, GENERICO)
        if bloqueada := _bloqueo(fila):
            return bloqueada
        if not verificar_clave(fila["hash"], datos.clave):
            _fallo(con, fila, "clave_incorrecta")
            return error(401, GENERICO)
        if fila["rol"] == "administrador":                            # segundo factor
            paso = None
            if fila["totp_cifrado"]:
                paso = verificar_totp(descifrar(fila["totp_cifrado"]).decode(), datos.codigo, fila["ultimo_paso_totp"])
            if paso is None or not _usar_paso_totp(con, fila["usuario"], paso):
                _fallo(con, fila, "totp_invalido")
                return error(401, GENERICO)
        con.execute("UPDATE usuarios SET fallos=0, bloqueado_hasta=0 WHERE usuario=?", (fila["usuario"],))
        token, expira = emitir_sesion(con, fila["usuario"])
        log.info("LOGIN_OK usuario=%s rol=%s", fila["usuario"], fila["rol"])
    resp = JSONResponse({"token": token, "rol": fila["rol"], "vence": expira})
    resp.set_cookie("sesion", token, httponly=True, secure=COOKIE_SECURE, samesite="strict", max_age=MAX_SESION_SEG)
    return resp


@app.post("/auth/validar")
def validar(datos: TokenIn):
    """Lo llama el servidor Go en cada solicitud protegida. Quien valida la sesión es este servicio."""
    with db() as con:
        ses, rol = verificar_token(con, datos.token)
        reauth = reautenticado(ses)
    return {"usuario": ses["usuario"], "rol": rol, "vigente": True, "reautenticado": reauth}


@app.post("/auth/logout")
def logout(request: Request, cuerpo: TokenIn | None = None, authorization: str | None = Header(default=None)):
    token = cuerpo.token if cuerpo else extraer_token(request, authorization)
    with db() as con:
        ses, _ = verificar_token(con, token, renovar=False)
        con.execute("UPDATE sesiones SET revocada=1 WHERE jti=?", (ses["jti"],))
        log.info("LOGOUT usuario=%s", ses["usuario"])
    resp = JSONResponse({"ok": True})
    resp.delete_cookie("sesion")
    return resp


@app.post("/auth/reautenticar")
def reautenticar(datos: ReauthIn, request: Request, authorization: str | None = Header(default=None)):
    """Para acciones críticas: el administrador vuelve a escribir su contraseña."""
    with db() as con:
        ses, _ = verificar_token(con, extraer_token(request, authorization))
        fila = con.execute("SELECT * FROM usuarios WHERE usuario=?", (ses["usuario"],)).fetchone()
        if bloqueada := _bloqueo(fila):
            return bloqueada
        if not verificar_clave(fila["hash"], datos.clave):
            _fallo(con, fila, "reauth_incorrecta")                 # con un token robado no se puede adivinar la clave sin límite
            return error(401, "Contraseña incorrecta.")
        con.execute("UPDATE sesiones SET reauth=? WHERE jti=?", (ahora(), ses["jti"]))
        con.execute("UPDATE usuarios SET fallos=0 WHERE usuario=?", (ses["usuario"],))
        log.info("REAUTH_OK usuario=%s", ses["usuario"])
    return {"ok": True, "valida_segundos": REAUTH_SEG}


@app.post("/auth/usuarios", status_code=201)
def crear(datos: NuevoUsuarioIn, request: Request, authorization: str | None = Header(default=None)):
    """Solo el administrador crea cuentas. Crear otro administrador es acción crítica: exige reingreso de contraseña."""
    with db() as con:
        _admin(con, request, authorization, "crear_usuario", exigir_reauth=datos.rol == "administrador")
    return crear_usuario(datos.usuario, datos.clave, datos.rol)


@app.put("/auth/usuarios/{usuario}/rol")
def cambiar_rol(usuario: Annotated[str, RutaApi(max_length=64)], datos: RolIn, request: Request,
                authorization: str | None = Header(default=None)):
    """Solo el administrador, y solo si reingresó su contraseña hace poco (acción crítica)."""
    with db() as con:
        ses = _admin(con, request, authorization, "cambiar_rol", exigir_reauth=True)
        if datos.rol not in ROLES:
            return error(400, "Rol no válido.")
        fila = con.execute("SELECT rol FROM usuarios WHERE usuario=?", (usuario,)).fetchone()
        if fila is None:
            return error(404, "El usuario no existe.")
        if fila["rol"] == "administrador" and datos.rol != "administrador" and _es_ultimo_admin(con):
            return error(400, "No se puede quitar el rol al último administrador.")
        con.execute("UPDATE usuarios SET rol=? WHERE usuario=?", (datos.rol, usuario))
        con.execute("UPDATE sesiones SET revocada=1 WHERE usuario=?", (usuario,))   # el rol cambió: tokens invalidados
        log.warning("ROL_CAMBIADO por=%s usuario=%s nuevo=%s", ses["usuario"], usuario, datos.rol)
    return {"usuario": usuario, "rol": datos.rol}


@app.post("/auth/clave")
def cambiar_clave(datos: ClaveIn, request: Request, authorization: str | None = Header(default=None)):
    with db() as con:
        ses, _ = verificar_token(con, extraer_token(request, authorization))
        fila = con.execute("SELECT * FROM usuarios WHERE usuario=?", (ses["usuario"],)).fetchone()
        if bloqueada := _bloqueo(fila):
            return bloqueada
        if not verificar_clave(fila["hash"], datos.clave_actual):
            _fallo(con, fila, "clave_actual_incorrecta")
            return error(401, "La contraseña actual no es correcta.")
        motivo = validar_politica(datos.clave_nueva)
        if motivo:
            return error(400, motivo)
        con.execute("UPDATE usuarios SET hash=?, fallos=0 WHERE usuario=?", (hashear(datos.clave_nueva), ses["usuario"]))
        con.execute("UPDATE sesiones SET revocada=1 WHERE usuario=?", (ses["usuario"],))  # todos los tokens quedan invalidados
        log.info("CLAVE_CAMBIADA usuario=%s", ses["usuario"])
    return {"ok": True}


# ----------------------------------------------------------------- administración y operación
@app.get("/salud")
def salud():
    """Comprobación de disponibilidad (RNF-02): responde 200 si el servicio y su base de datos funcionan."""
    with db() as con:
        con.execute("SELECT 1")
    return {"estado": "ok"}


@app.get("/auth/yo")
def yo(request: Request, authorization: str | None = Header(default=None)):
    """Datos de la sesión actual."""
    with db() as con:
        ses, rol = verificar_token(con, extraer_token(request, authorization))
        reauth = reautenticado(ses)
    return {"usuario": ses["usuario"], "rol": rol, "reautenticado": reauth}


@app.get("/auth/usuarios")
def listar_usuarios(request: Request, authorization: str | None = Header(default=None)):
    """Solo el administrador. Nunca devuelve hashes ni secretos."""
    with db() as con:
        _admin(con, request, authorization, "listar_usuarios")
        filas = con.execute("SELECT usuario, rol, bloqueado_hasta FROM usuarios ORDER BY usuario").fetchall()
    t = ahora()
    return [{"usuario": f["usuario"], "rol": f["rol"], "bloqueada": f["bloqueado_hasta"] > t} for f in filas]


@app.post("/auth/usuarios/{usuario}/desbloquear")
def desbloquear(usuario: Annotated[str, RutaApi(max_length=64)], request: Request, authorization: str | None = Header(default=None)):
    """Levanta el bloqueo de una cuenta antes de que venza. Acción crítica: exige reingreso de contraseña."""
    with db() as con:
        ses = _admin(con, request, authorization, "desbloquear", exigir_reauth=True)
        if con.execute("SELECT 1 FROM usuarios WHERE usuario=?", (usuario,)).fetchone() is None:
            return error(404, "El usuario no existe.")
        con.execute("UPDATE usuarios SET fallos=0, bloqueado_hasta=0 WHERE usuario=?", (usuario,))
        log.warning("CUENTA_DESBLOQUEADA por=%s usuario=%s", ses["usuario"], usuario)
    return {"usuario": usuario, "bloqueada": False}


@app.delete("/auth/usuarios/{usuario}")
def eliminar_usuario(usuario: Annotated[str, RutaApi(max_length=64)], request: Request, authorization: str | None = Header(default=None)):
    """Elimina una cuenta y sus sesiones. Acción crítica. No permite borrarse a sí mismo ni al último administrador."""
    with db() as con:
        ses = _admin(con, request, authorization, "eliminar_usuario", exigir_reauth=True)
        fila = con.execute("SELECT rol FROM usuarios WHERE usuario=?", (usuario,)).fetchone()
        if fila is None:
            return error(404, "El usuario no existe.")
        if usuario == ses["usuario"]:
            return error(400, "No puede eliminar su propia cuenta.")
        if fila["rol"] == "administrador" and _es_ultimo_admin(con):
            return error(400, "No se puede eliminar al último administrador.")
        con.execute("DELETE FROM sesiones WHERE usuario=?", (usuario,))
        con.execute("DELETE FROM usuarios WHERE usuario=?", (usuario,))
        log.warning("USUARIO_ELIMINADO por=%s usuario=%s", ses["usuario"], usuario)
    return {"usuario": usuario, "eliminado": True}


@app.post("/auth/registro", status_code=201)
def registro(datos: RegistroIn):
    """Autorregistro de EMPLEADOS. Apagado por defecto: se activa con AUTH_REGISTRO_ABIERTO=1.
    Nunca crea administradores (esos los crea otro administrador o crear_usuario.py)."""
    if os.environ.get("AUTH_REGISTRO_ABIERTO", "0") != "1":
        return error(403, "El registro abierto está deshabilitado.")
    return crear_usuario(datos.usuario, datos.clave, "empleado")
