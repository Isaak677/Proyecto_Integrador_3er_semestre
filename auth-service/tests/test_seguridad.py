# -*- coding: utf-8 -*-
"""Pruebas de seguridad de la Fase 3 (PS-xx del plan de la Fase 2).
Ejecutar:  pytest -v        (cada prueba lleva en el nombre el código PS que comprueba)
Usan cuentas y contraseñas de PRUEBA, una base de datos temporal y un reloj simulado."""
import logging
import sqlite3
import sys
import types
from pathlib import Path

import pyotp
import pytest
from fastapi.testclient import TestClient

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

CLAVE = "Prueba-Segura-2026"          # contraseña de prueba (no es real)
CLAVE_ADMIN = "Admin-Prueba-2026"


@pytest.fixture()
def ctx(tmp_path, monkeypatch):
    monkeypatch.setenv("AUTH_DB", str(tmp_path / "prueba.db"))
    monkeypatch.setenv("AUTH_KEYS", str(tmp_path / "claves.json"))
    import main
    main.claves.cache_clear()
    reloj = {"t": 1_800_000_000.0}
    monkeypatch.setattr(main, "ahora", lambda: reloj["t"])
    c = TestClient(main.app, base_url="https://testserver")
    return types.SimpleNamespace(main=main, c=c, reloj=reloj, db=tmp_path / "prueba.db")


def login(ctx, usuario, clave=CLAVE, codigo=None):
    cuerpo = {"usuario": usuario, "clave": clave}
    if codigo:
        cuerpo["codigo"] = codigo
    return ctx.c.post("/auth/login", json=cuerpo)


def login_admin(ctx, usuario, secreto, clave=CLAVE_ADMIN):
    ctx.reloj["t"] += 31                      # un código TOTP nuevo en cada ingreso
    return login(ctx, usuario, clave, pyotp.TOTP(secreto).at(ctx.reloj["t"]))


def bearer(token):
    return {"Authorization": f"Bearer {token}"}


def validar(ctx, token):
    return ctx.c.post("/auth/validar", json={"token": token})


@pytest.fixture()
def mundo(ctx):
    """Un administrador, dos empleados y la sesión del administrador."""
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    ctx.main.crear_usuario("emp_dos", CLAVE, "empleado")
    adm = ctx.main.crear_usuario("admin_prueba", CLAVE_ADMIN, "administrador")
    ctx.secreto = adm["totp_secreto"]
    r = login_admin(ctx, "admin_prueba", ctx.secreto)
    assert r.status_code == 200
    ctx.tok_admin = r.json()["token"]
    return ctx


# ---------------------------------------------------------------- PS-01 (positiva)
def test_PS01_login_valido_empleado(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    r = login(ctx, "emp_prueba")
    assert r.status_code == 200
    assert r.json()["rol"] == "empleado" and r.json()["token"]


# ---------------------------------------------------------------- PS-02 (negativa)
def test_PS02_clave_incorrecta_mensaje_generico(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    mala = login(ctx, "emp_prueba", "otra-clave-incorrecta")
    inexistente = login(ctx, "no_existe", CLAVE)
    assert mala.status_code == inexistente.status_code == 401
    assert mala.json() == inexistente.json() == {"detalle": "Credenciales inválidas"}   # no revela qué falló
    assert "token" not in mala.json() and "sesion" not in mala.cookies


# ---------------------------------------------------------------- PS-03 (negativa)
def test_PS03_bloqueo_tras_5_fallos(ctx, caplog):
    caplog.set_level(logging.INFO, logger="auth")
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    for _ in range(5):
        assert login(ctx, "emp_prueba", "incorrecta-123456").status_code == 401
    sexto = login(ctx, "emp_prueba", CLAVE)                  # contraseña CORRECTA
    assert sexto.status_code == 423 and "token" not in sexto.json()
    assert "CUENTA_BLOQUEADA" in caplog.text and "LOGIN_BLOQUEADO" in caplog.text
    ctx.reloj["t"] += 15 * 60 + 1                            # pasan 15 minutos
    assert login(ctx, "emp_prueba").status_code == 200


# ---------------------------------------------------------------- PS-04 (protección)
def test_PS04_contrasenas_como_hash_con_sal(ctx):
    ctx.main.crear_usuario("emp_uno", CLAVE, "empleado")
    ctx.main.crear_usuario("emp_dos", CLAVE, "empleado")       # misma contraseña
    adm = ctx.main.crear_usuario("admin_prueba", CLAVE_ADMIN, "administrador")
    filas = sqlite3.connect(ctx.db).execute("SELECT usuario, hash, totp_cifrado FROM usuarios").fetchall()
    hashes = {u: h for u, h, _ in filas}
    assert all(h.startswith("$argon2id$") for h in hashes.values())
    assert hashes["emp_uno"] != hashes["emp_dos"]              # sal distinta por cuenta
    crudo = ctx.db.read_bytes()
    assert CLAVE.encode() not in crudo and CLAVE_ADMIN.encode() not in crudo     # nunca en texto plano
    assert adm["totp_secreto"].encode() not in crudo                              # el secreto TOTP va cifrado


# ---------------------------------------------------------------- PS-06 (acceso denegado)
def test_PS06_empleado_no_puede_cambiarse_el_rol(mundo):
    tok = login(mundo, "emp_prueba").json()["token"]
    r = mundo.c.put("/auth/usuarios/emp_prueba/rol", json={"rol": "administrador"}, headers=bearer(tok))
    assert r.status_code == 403
    assert sqlite3.connect(mundo.db).execute("SELECT rol FROM usuarios WHERE usuario='emp_prueba'").fetchone()[0] == "empleado"
    r3 = mundo.c.post("/auth/usuarios", json={"usuario": "intruso1", "clave": CLAVE, "rol": "empleado"}, headers=bearer(tok))
    assert r3.status_code == 403                               # un empleado tampoco crea cuentas
    r2 = mundo.c.post("/auth/login", json={"usuario": "emp_prueba", "clave": CLAVE, "rol": "administrador"})
    assert r2.json()["rol"] == "empleado"                      # un rol enviado por el cliente se ignora


# ---------------------------------------------------------------- PS-09 (negativa)
def test_PS09_token_alterado_y_vencido(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    tok = login(ctx, "emp_prueba").json()["token"]
    alterado = tok[:-3] + ("AAA" if not tok.endswith("AAA") else "BBB")
    assert validar(ctx, alterado).status_code == 401
    ctx.reloj["t"] += 31 * 60                                  # 31 minutos sin actividad
    r = validar(ctx, tok)
    assert r.status_code == 401 and r.json()["motivo"] == "vencida"


def test_PS09_la_actividad_renueva_la_sesion(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    tok = login(ctx, "emp_prueba").json()["token"]
    for _ in range(3):
        ctx.reloj["t"] += 20 * 60
        assert validar(ctx, tok).status_code == 200
    ctx.reloj["t"] += 8 * 3600                                 # supera el máximo de 8 horas
    assert validar(ctx, tok).status_code == 401


# ---------------------------------------------------------------- PS-12 / PS-13 (TOTP)
def test_PS12_totp_incorrecto_vencido_o_reusado(ctx):
    adm = ctx.main.crear_usuario("admin_prueba", CLAVE_ADMIN, "administrador")
    totp = pyotp.TOTP(adm["totp_secreto"])
    assert login(ctx, "admin_prueba", CLAVE_ADMIN, "000000").status_code == 401          # incorrecto
    assert login(ctx, "admin_prueba", CLAVE_ADMIN).status_code == 401                    # sin código
    viejo = totp.at(ctx.reloj["t"] - 300)
    assert login(ctx, "admin_prueba", CLAVE_ADMIN, viejo).status_code == 401             # vencido
    bueno = totp.at(ctx.reloj["t"])
    assert login(ctx, "admin_prueba", CLAVE_ADMIN, bueno).status_code == 200
    assert login(ctx, "admin_prueba", CLAVE_ADMIN, bueno).status_code == 401             # ya usado


def test_PS13_admin_con_totp_correcto_entra(ctx):
    adm = ctx.main.crear_usuario("admin_prueba", CLAVE_ADMIN, "administrador")
    r = login_admin(ctx, "admin_prueba", adm["totp_secreto"])
    assert r.status_code == 200 and r.json()["rol"] == "administrador"


# ---------------------------------------------------------------- PS-14 (negativa)
def test_PS14_token_rechazado_tras_cerrar_sesion_y_cambiar_clave(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    tok = login(ctx, "emp_prueba").json()["token"]
    assert ctx.c.post("/auth/logout", headers=bearer(tok)).status_code == 200
    assert validar(ctx, tok).status_code == 401
    tok2 = login(ctx, "emp_prueba").json()["token"]
    r = ctx.c.post("/auth/clave", json={"clave_actual": CLAVE, "clave_nueva": "Nueva-Segura-2027"}, headers=bearer(tok2))
    assert r.status_code == 200
    assert validar(ctx, tok2).status_code == 401
    assert login(ctx, "emp_prueba", CLAVE).status_code == 401
    assert login(ctx, "emp_prueba", "Nueva-Segura-2027").status_code == 200


# ---------------------------------------------------------------- PS-15 (negativa)
def test_PS15_token_anterior_se_rechaza_tras_nuevo_login(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    viejo = login(ctx, "emp_prueba").json()["token"]
    nuevo = login(ctx, "emp_prueba").json()["token"]
    assert viejo != nuevo
    assert validar(ctx, viejo).status_code == 401
    assert validar(ctx, nuevo).status_code == 200


# ---------------------------------------------------------------- PS-16 (protección)
def test_PS16_atributos_de_la_cookie(ctx):
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    cookie = login(ctx, "emp_prueba").headers["set-cookie"].lower()
    assert "httponly" in cookie and "secure" in cookie and "samesite=strict" in cookie


# ---------------------------------------------------------------- PS-17 (negativa)
def test_PS17_reglas_de_contrasena(mundo):
    h = bearer(mundo.tok_admin)
    corta = mundo.c.post("/auth/usuarios", json={"usuario": "nuevo_a", "clave": "corta123", "rol": "empleado"}, headers=h)
    comun = mundo.c.post("/auth/usuarios", json={"usuario": "nuevo_b", "clave": "password12345", "rol": "empleado"}, headers=h)
    ok = mundo.c.post("/auth/usuarios", json={"usuario": "nuevo_c", "clave": "Una-Clave-Larga-2026", "rol": "empleado"}, headers=h)
    assert corta.status_code == 400 and "12 caracteres" in corta.json()["detalle"]
    assert comun.status_code == 400 and "común" in comun.json()["detalle"]
    assert ok.status_code == 201


# ---------------------------------------------------------------- PS-18 (acción crítica)
def test_PS18_accion_critica_exige_reingreso_de_contrasena(mundo):
    h = bearer(mundo.tok_admin)
    sin = mundo.c.put("/auth/usuarios/emp_dos/rol", json={"rol": "administrador"}, headers=h)
    assert sin.status_code == 403 and "Reingrese" in sin.json()["detalle"]
    assert mundo.c.post("/auth/reautenticar", json={"clave": "incorrecta-1234"}, headers=h).status_code == 401
    tok_emp = login(mundo, "emp_dos").json()["token"]
    assert mundo.c.post("/auth/reautenticar", json={"clave": CLAVE_ADMIN}, headers=h).status_code == 200
    con = mundo.c.put("/auth/usuarios/emp_dos/rol", json={"rol": "administrador"}, headers=h)
    assert con.status_code == 200
    assert validar(mundo, tok_emp).status_code == 401           # el rol cambió: su token queda invalidado


# ---------------------------------------------------------------- RNF: el registro no contiene contraseñas
def test_el_registro_no_contiene_contrasenas(ctx, caplog):
    caplog.set_level(logging.INFO, logger="auth")
    ctx.main.crear_usuario("emp_prueba", CLAVE, "empleado")
    login(ctx, "emp_prueba", "otra-clave-incorrecta")
    login(ctx, "emp_prueba", CLAVE)
    assert CLAVE not in caplog.text and "otra-clave-incorrecta" not in caplog.text
    assert "LOGIN_OK" in caplog.text and "LOGIN_FALLIDO" in caplog.text
