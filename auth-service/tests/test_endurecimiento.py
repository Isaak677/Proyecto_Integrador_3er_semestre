# -*- coding: utf-8 -*-
"""Pruebas de la revisión de seguridad (H-01 … H-12). Cada una demuestra un hallazgo y comprueba su corrección."""
import base64
import importlib
import logging
import os
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_seguridad import CLAVE, CLAVE_ADMIN, bearer, ctx, login, mundo, validar  # noqa: F401,E402


def reautenticar(m, tok=None):
    r = m.c.post("/auth/reautenticar", json={"clave": CLAVE_ADMIN}, headers=bearer(tok or m.tok_admin))
    assert r.status_code == 200


# H-01: los intentos fallidos simultáneos no deben "perderse" (fuerza bruta en paralelo)
def test_H01_fallos_simultaneos_no_se_pierden(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    with ctx.main.db() as con:
        vieja = con.execute("SELECT * FROM usuarios WHERE usuario='emp_prueba'").fetchone()
        ctx.main._fallo(con, vieja, "x")
        ctx.main._fallo(con, vieja, "x")          # misma lectura antigua: equivale a dos intentos a la vez
        assert con.execute("SELECT fallos FROM usuarios WHERE usuario='emp_prueba'").fetchone()[0] == 2


# H-02: con un token robado no se puede adivinar la contraseña sin límite
def test_H02_reautenticar_bloquea_tras_5_fallos(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    tok = login(ctx, "emp_prueba").json()["token"]
    for _ in range(5):
        assert ctx.c.post("/auth/reautenticar", json={"clave": "incorrecta-1234"}, headers=bearer(tok)).status_code == 401
    assert ctx.c.post("/auth/reautenticar", json={"clave": CLAVE}, headers=bearer(tok)).status_code == 423
    assert login(ctx, "emp_prueba").status_code == 423


def test_H02_cambiar_clave_bloquea_tras_5_fallos(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    tok = login(ctx, "emp_prueba").json()["token"]
    malo = {"clave_actual": "incorrecta-1234", "clave_nueva": "Otra-Clave-Larga-2026"}
    for _ in range(5):
        assert ctx.c.post("/auth/clave", json=malo, headers=bearer(tok)).status_code == 401
    bueno = {"clave_actual": CLAVE, "clave_nueva": "Otra-Clave-Larga-2026"}
    assert ctx.c.post("/auth/clave", json=bueno, headers=bearer(tok)).status_code == 423


# H-03: crear otro administrador es una acción crítica (como cambiar un rol)
def test_H03_crear_administrador_exige_reingreso(mundo):
    h = bearer(mundo.tok_admin)
    nuevo = {"usuario": "admin_dos", "clave": "Una-Clave-Larga-2026", "rol": "administrador"}
    r = mundo.c.post("/auth/usuarios", json=nuevo, headers=h)
    assert r.status_code == 403 and "Reingrese" in r.json()["detalle"]
    reautenticar(mundo)
    r = mundo.c.post("/auth/usuarios", json=nuevo, headers=h)
    assert r.status_code == 201 and "totp_secreto" in r.json()


# H-04: no se puede dejar al sistema sin administradores cambiando un rol
def test_H04_no_se_quita_el_rol_al_ultimo_administrador(mundo):
    reautenticar(mundo)
    r = mundo.c.put("/auth/usuarios/admin_prueba/rol", json={"rol": "empleado"}, headers=bearer(mundo.tok_admin))
    assert r.status_code == 400 and "último administrador" in r.json()["detalle"]


# H-05: entradas con tamaño máximo (una contraseña enorme obligaría a Argon2 a trabajar de más)
def test_H05_entradas_con_limite_y_sin_eco(ctx):
    r = ctx.c.post("/auth/login", json={"usuario": "x" * 65, "clave": "a"})
    assert r.status_code == 422
    r = ctx.c.post("/auth/login", json={"usuario": "emp", "clave": "A1" * 1000})
    assert r.status_code == 422 and "A1A1" not in r.text and "input" not in r.text      # no repite lo recibido
    assert ctx.c.post("/auth/login", json={"usuario": "emp"}).status_code == 422
    assert "detalle" in ctx.c.post("/auth/login", json={"usuario": "emp"}).json()


def test_H05_cuerpo_demasiado_grande(ctx):
    r = ctx.c.post("/auth/login", content=b'{"usuario":"' + b"a" * 20000 + b'","clave":"x"}', headers={"Content-Type": "application/json"})
    assert r.status_code == 413


# H-06: nadie puede falsificar líneas del registro con saltos de línea en un nombre
def test_H06_registro_sin_inyeccion_de_lineas(mundo, caplog):
    caplog.set_level(logging.INFO, logger="auth")
    login(mundo, "x\n2026-01-01 LOGIN_OK usuario=admin_prueba")
    tok = login(mundo, "emp_prueba").json()["token"]
    mundo.c.put("/auth/usuarios/x%0AFALSO_EVENTO/rol", json={"rol": "empleado"}, headers=bearer(tok))
    assert "\n2026-01-01 LOGIN_OK" not in caplog.text and "\nFALSO_EVENTO" not in caplog.text


# H-07: un código TOTP solo sirve una vez, aun con dos ingresos simultáneos
def test_H07_codigo_totp_de_un_solo_uso(ctx):
    ctx.main.crear_usuario("admin_prueba", CLAVE_ADMIN, "administrador")
    with ctx.main.db() as con:
        assert ctx.main._usar_paso_totp(con, "admin_prueba", 100) is True
        assert ctx.main._usar_paso_totp(con, "admin_prueba", 100) is False
        assert ctx.main._usar_paso_totp(con, "admin_prueba", 99) is False
        assert ctx.main._usar_paso_totp(con, "admin_prueba", 101) is True


# H-08: cabeceras que evitan que se guarden en caché respuestas con tokens
def test_H08_cabeceras_de_seguridad(ctx):
    r = ctx.c.get("/salud")
    assert r.headers["cache-control"] == "no-store" and r.headers["x-content-type-options"] == "nosniff"


# H-09: claves de firma y cifrado válidas y completas (sin configuración implícita insegura)
def test_H09_claves_de_entorno_se_validan(ctx, monkeypatch):
    buena = base64.b64encode(os.urandom(32)).decode()
    casos = [("corta", buena),                        # secreto JWT débil
             ("s" * 40, base64.b64encode(os.urandom(16)).decode()),   # clave AES de 128 bits
             ("s" * 40, "esto-no-es-base64!!"),
             ("s" * 40, None), (None, buena)]         # solo una de las dos definidas
    for jwt_secret, totp in casos:
        for nombre, valor in (("AUTH_JWT_SECRET", jwt_secret), ("AUTH_TOTP_KEY", totp)):
            monkeypatch.delenv(nombre, raising=False)
            if valor:
                monkeypatch.setenv(nombre, valor)
        ctx.main.claves.cache_clear()
        with pytest.raises(RuntimeError):
            ctx.main.claves()
    monkeypatch.setenv("AUTH_JWT_SECRET", "s" * 40)
    monkeypatch.setenv("AUTH_TOTP_KEY", buena)
    ctx.main.claves.cache_clear()
    assert ctx.main.claves()[0] == "s" * 40


@pytest.mark.skipif(sys.platform == "win32", reason="los permisos POSIX no aplican en Windows")
def test_H09_claves_json_solo_lectura_del_dueno(ctx, monkeypatch):
    monkeypatch.delenv("AUTH_JWT_SECRET", raising=False)
    monkeypatch.delenv("AUTH_TOTP_KEY", raising=False)
    ctx.main.claves.cache_clear()
    ctx.main.claves()
    assert (Path(os.environ["AUTH_KEYS"]).stat().st_mode & 0o077) == 0
    assert (ctx.db.stat().st_mode & 0o077) == 0 if ctx.db.exists() else True


# H-10: la documentación interactiva se puede apagar en producción
def test_H10_docs_se_pueden_desactivar(monkeypatch):
    from fastapi.testclient import TestClient
    import main
    monkeypatch.setenv("AUTH_DOCS", "0")
    try:
        apagada = importlib.reload(main)
        c = TestClient(apagada.app)
        assert c.get("/docs").status_code == 404 and c.get("/openapi.json").status_code == 404
    finally:
        monkeypatch.delenv("AUTH_DOCS", raising=False)
        importlib.reload(main)
    assert TestClient(main.app).get("/docs").status_code == 200


# H-13: la página web inicia sesión directo contra este servicio (CORS solo para orígenes autorizados)
PEDIDO_PREVIO = {"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type"}


def test_H13_cors_solo_para_la_pagina_autorizada(ctx):
    permitido = {"Origin": "http://127.0.0.1:9000", **PEDIDO_PREVIO}
    r = ctx.c.options("/auth/login", headers=permitido)
    assert r.status_code == 200 and r.headers["access-control-allow-origin"] == "http://127.0.0.1:9000"
    assert "access-control-allow-credentials" not in r.headers         # sin cookies entre sitios
    assert "POST" in r.headers["access-control-allow-methods"] and "DELETE" not in r.headers["access-control-allow-methods"]
    r = ctx.c.options("/auth/login", headers={"Origin": "http://sitio-malo.example", **PEDIDO_PREVIO})
    assert "access-control-allow-origin" not in r.headers


def test_H13_login_desde_la_pagina_devuelve_token_y_cabecera_cors(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    r = ctx.c.post("/auth/login", json={"usuario": "emp_prueba", "clave": CLAVE}, headers={"Origin": "http://127.0.0.1:9000"})
    assert r.status_code == 200 and r.json()["token"] and r.headers["access-control-allow-origin"] == "http://127.0.0.1:9000"
    r = ctx.c.post("/auth/login", json={"usuario": "emp_prueba", "clave": CLAVE}, headers={"Origin": "http://sitio-malo.example"})
    assert "access-control-allow-origin" not in r.headers              # el navegador no le entregaría la respuesta a otro sitio


def test_H13_comodin_no_se_acepta_y_el_origen_se_configura(monkeypatch):
    from fastapi.testclient import TestClient
    import main
    monkeypatch.setenv("AUTH_ORIGENES", "*, https://web.empresa.local/ ")
    try:
        recargado = importlib.reload(main)
        assert recargado.origenes_permitidos() == ["https://web.empresa.local"]
        c = TestClient(recargado.app)
        ok = c.options("/auth/login", headers={"Origin": "https://web.empresa.local", **PEDIDO_PREVIO})
        assert ok.headers["access-control-allow-origin"] == "https://web.empresa.local"
        otro = c.options("/auth/login", headers={"Origin": "https://otro.example", **PEDIDO_PREVIO})
        assert "access-control-allow-origin" not in otro.headers
    finally:
        monkeypatch.delenv("AUTH_ORIGENES", raising=False)
        importlib.reload(main)
