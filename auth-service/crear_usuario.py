# -*- coding: utf-8 -*-
"""Crea una cuenta desde la terminal (la primera cuenta de administrador se crea así).
Uso:  python crear_usuario.py <usuario> <administrador|empleado>
La contraseña se pide sin mostrarla en pantalla y nunca queda en el historial."""
import getpass
import sys

import main

if len(sys.argv) != 3:
    sys.exit("Uso: python crear_usuario.py <usuario> <administrador|empleado>")
usuario, rol = sys.argv[1], sys.argv[2]
clave = getpass.getpass("Contraseña (mínimo 12 caracteres): ")
try:
    r = main.crear_usuario(usuario, clave, rol)
except main.CuentaError as e:
    sys.exit(f"Error: {e.mensaje}")
print(f"Cuenta creada: {r['usuario']} ({r['rol']})")
if "totp_uri" in r:
    print("Agregue esta cuenta a su aplicación autenticadora (Google Authenticator, Authy, etc.).")
    print("Secreto TOTP (guárdelo; solo se muestra ahora):", r["totp_secreto"])
    print("URI para generar el código QR:", r["totp_uri"])
