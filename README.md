# Proyecto Integrador, tercer nivel: gestión de videos de capacitación
Plataforma Empresarial Distribuida - Gestión de videos de Capacitación

Universidad Internacional del Ecuador (UIDE), Ingeniería en Sistemas de la Información.  Materia: Programación Orientada a Objetos (POO), Grupo 1.

## Equipo de Trabajo
* Nicolás Villacrés
* Isaak Romero
* Henry Quijia
* Docente: Ing. María del Carmen Salazar Torres
* Link del video: https://drive.google.com/file/d/16sF58nGr6EI_b16k7fAoWJ7K5oKXhajI/view?usp=drivesdk

## Contenido del repositorio
| Carpeta | Qué hay |
|---|---|
| `app-go/` | Servidor y cliente de consola en Go. Instrucciones para ejecutarlo, usuarios de prueba y créditos: [app-go/README.md](app-go/README.md) |
| `auth-service/` | Servicio de autenticación en FastAPI (inicio de sesión, roles y código TOTP) |
| `docs/` | Informes de cada fase en PDF y carpeta `docs/diagramas` con los diagramas (explicados en [docs/diagramas/README.md](docs/diagramas/README.md)) |
| `Network/` | Prototipo de red del proyecto (Packet Tracer) |

## Fase 2
Documento de análisis y requisitos: [Fase2_POO_Grupo1.pdf](docs/Fase2_POO_Grupo1.pdf)
Diagrama de clases corregido (Figura 2): [Figura2_diagrama_de_clases.png](docs/diagramas/Figura2_diagrama_de_clases.png)

## Fase 3
Documento de diseño: [Fase3_POO_Grupo1.pdf](docs/Fase3_POO_Grupo1.pdf)
Diagramas de la fase (arquitectura, componentes, clases y secuencia): carpeta [docs/diagramas](docs/diagramas), archivos `F3_Figura1` a `F3_Figura8`.

## Fase 4
Informe de programación y pruebas: [Fase4_POO_Grupo1.pdf](docs/Fase4_POO_Grupo1.pdf)
Diagrama de clases de la Fase 4: [F4_diagrama_clases.png](docs/diagramas/F4_diagrama_clases.png) (editable en `F4_diagrama_clases.drawio`).
Para ejecutar el programa, sigan [app-go/README.md](app-go/README.md).

## Interfaz gráfica

La interfaz ayuda a que un usuario pueda utilizar la aplicación de manera más sencilla y rápida. Es una página web que se abre en el navegador; no hay que instalar nada en el equipo del usuario.

La página la entrega el mismo servidor Go que usábamos en la Fase 4. Solo hay que levantar en PowerShell el servicio de FastAPI y el servidor Go, y después escribir en el navegador la dirección `http://IP-del-servidor:9000`. El código de la interfaz está en la carpeta `app-go/internal/web`.

Informe de esta fase: [Interfaz_POO_Grupo1.pdf](docs/Interfaz_POO_Grupo1.pdf)

### Requisitos
- Go 1.20 o superior
- Python 3.10 o superior
- Dos equipos en la misma red, un navegador

### Instalación (una sola vez)
```
git clone https://github.com/Isaak677/Proyecto_Integrador_3er_semestre.git
cd Proyecto_Integrador_3er_semestre\auth-service
pip install -r requirements.txt
python crear_usuario.py emp_prueba empleado
python crear_usuario.py admin_prueba administrador
```
Avisa lo del secreto TOTP y la app autenticadora

Abrir los puertos en el equipo servidor (PowerShell como administrador):
```
New-NetFirewallRule -DisplayName "POO FastAPI y Go" -Direction Inbound -Protocol TCP -LocalPort 8000,9000 -Action Allow
```

### Ejecutar (equipo servidor, IP de ejemplo 192.168.100.7)
Ventana 1, carpeta `auth-service`:
```
$env:AUTH_COOKIE_SECURE="0"
$env:AUTH_ORIGENES="http://192.168.100.7:9000"
python -m uvicorn main:app --host 192.168.100.7 --port 8000
```
Ventana 2, carpeta `app-go`:
```
$env:BIND_ADDR="192.168.100.7"
$env:AUTH_URL="http://192.168.100.7:8000"
$env:AUTH_URL_PUBLICA="http://192.168.100.7:8000"
go run ./cmd/servidor
```
En el otro equipo: abrir `http://192.168.100.7:9000` en el navegador.

### Problemas comunes
El ping que falla es causado por el firewall, la IP del Wi-Fi vs. la del cable, las variables $env que solo duran en su ventana, la IP que puede cambiar si se reinicia el router

### Librerías nuevas
La página usa solo HTML, CSS y JavaScript sin frameworks, y el servidor solo la biblioteca estándar de Go

## Tablero de tareas

Tareas de cada fase y su responsable: https://github.com/users/Isaak677/projects/1

## Licencia
MIT, ver el archivo [LICENSE](LICENSE).
