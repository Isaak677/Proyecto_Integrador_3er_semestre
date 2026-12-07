# -*- coding: utf-8 -*-
"""Pruebas de administración y operación del servicio (se suman a las PS-xx)."""
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_seguridad import CLAVE, CLAVE_ADMIN, bearer, ctx, login, mundo, validar  # noqa: F401,E402


def reautenticar(m):
    assert m.c.post("/auth/reautenticar", json={"clave": CLAVE_ADMIN}, headers=bearer(m.tok_admin)).status_code == 200


def test_salud(ctx):
    r = ctx.c.get("/salud")
    assert r.status_code == 200 and r.json() == {"estado": "ok"}


def test_yo_devuelve_la_sesion_y_exige_token(mundo):
    r = mundo.c.get("/auth/yo", headers=bearer(mundo.tok_admin))
    assert r.status_code == 200 and r.json()["usuario"] == "admin_prueba" and r.json()["rol"] == "administrador"
    mundo.c.cookies.clear()                      # el cliente de pruebas guarda la cookie del login
    assert mundo.c.get("/auth/yo").status_code == 401


def test_listar_usuarios_solo_admin_y_sin_secretos(mundo):
    r = mundo.c.get("/auth/usuarios", headers=bearer(mundo.tok_admin))
    assert r.status_code == 200
    assert {u["usuario"] for u in r.json()} == {"emp_prueba", "emp_dos", "admin_prueba"}
    assert "hash" not in r.text and "totp" not in r.text
    tok_emp = login(mundo, "emp_prueba").json()["token"]
    assert mundo.c.get("/auth/usuarios", headers=bearer(tok_emp)).status_code == 403
    mundo.c.cookies.clear()
    assert mundo.c.get("/auth/usuarios").status_code == 401


def test_desbloquear_exige_reingreso_y_levanta_el_bloqueo(mundo):
    for _ in range(5):
        login(mundo, "emp_dos", "incorrecta-1234")
    assert login(mundo, "emp_dos").status_code == 423
    h = bearer(mundo.tok_admin)
    assert mundo.c.post("/auth/usuarios/emp_dos/desbloquear", headers=h).status_code == 403   # sin reingreso
    reautenticar(mundo)
    assert mundo.c.post("/auth/usuarios/emp_dos/desbloquear", headers=h).status_code == 200
    assert login(mundo, "emp_dos").status_code == 200
    assert mundo.c.post("/auth/usuarios/no_existe/desbloquear", headers=h).status_code == 404


def test_eliminar_usuario_invalida_su_sesion(mundo):
    h = bearer(mundo.tok_admin)
    tok = login(mundo, "emp_dos").json()["token"]
    assert mundo.c.delete("/auth/usuarios/emp_dos", headers=h).status_code == 403             # sin reingreso
    reautenticar(mundo)
    assert mundo.c.delete("/auth/usuarios/emp_dos", headers=h).status_code == 200
    assert validar(mundo, tok).status_code == 401
    assert login(mundo, "emp_dos").status_code == 401
    assert mundo.c.delete("/auth/usuarios/emp_dos", headers=h).status_code == 404


def test_no_se_puede_eliminar_a_si_mismo_ni_dejar_sin_administrador(mundo):
    h = bearer(mundo.tok_admin)
    reautenticar(mundo)
    r = mundo.c.delete("/auth/usuarios/admin_prueba", headers=h)
    assert r.status_code == 400 and "propia" in r.json()["detalle"]


def test_empleado_no_puede_eliminar(mundo):
    tok = login(mundo, "emp_prueba").json()["token"]
    assert mundo.c.delete("/auth/usuarios/emp_dos", headers=bearer(tok)).status_code == 403


def test_registro_abierto_apagado_por_defecto_y_solo_crea_empleados(mundo, monkeypatch):
    cuerpo = {"usuario": "nuevo_emp", "clave": "Una-Clave-Larga-2026"}
    monkeypatch.delenv("AUTH_REGISTRO_ABIERTO", raising=False)
    assert mundo.c.post("/auth/registro", json=cuerpo).status_code == 403
    monkeypatch.setenv("AUTH_REGISTRO_ABIERTO", "1")
    r = mundo.c.post("/auth/registro", json=cuerpo)
    assert r.status_code == 201 and r.json()["rol"] == "empleado" and "totp_secreto" not in r.json()
    # el cuerpo no puede pedir rol: un campo extra se ignora
    r2 = mundo.c.post("/auth/registro", json={"usuario": "intruso", "clave": "Una-Clave-Larga-2026", "rol": "administrador"})
    assert r2.status_code == 201 and r2.json()["rol"] == "empleado"
    assert mundo.c.post("/auth/registro", json={"usuario": "x1", "clave": "corta"}).status_code == 400
    assert mundo.c.post("/auth/registro", json=cuerpo).status_code == 409
