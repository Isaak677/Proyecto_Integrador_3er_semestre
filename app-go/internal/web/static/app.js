"use strict";
/* Interfaz web de videos. Usa exactamente las mismas rutas del servidor que antes:
   /api/login, /api/yo, /api/logout, /videos, /videos/{id}, /videos/{id}/descargar. */
const $ = (id) => document.getElementById(id);
const estado = { rol: "", usuario: "", categorias: [], filtro: "", videoActual: "", porId: {} };
const ROLES = { administrador: "Administrador", empleado: "Empleado" };
const TITULOS = { videos: "Mis videos", subir: "Subir video", resultados: "Resultados de capacitación" };
const NS = "http://www.w3.org/2000/svg";

/* ---------- utilidades de interfaz ---------- */
function icono(nombre) {
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("class", "icono");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  const uso = document.createElementNS(NS, "use");
  uso.setAttribute("href", "#i-" + nombre);
  svg.append(uso);
  return svg;
}

function caja(tipo, texto) {
  const c = document.createElement("div");
  c.className = "aviso-caja " + tipo;
  c.append(icono(tipo === "ok" ? "check" : tipo === "error" ? "alert" : "info"));
  const p = document.createElement("p");
  p.textContent = texto;                       // textContent: nunca se interpreta HTML
  c.append(p);
  return c;
}

function poner(id, tipo, texto) {
  const cont = $(id);
  cont.replaceChildren();
  if (texto) cont.append(caja(tipo, texto));
}

function aviso(tipo, texto) {
  const cont = $("aviso");
  cont.replaceChildren();
  if (!texto) return;
  const c = caja(tipo, texto);
  const x = document.createElement("button");
  x.type = "button";
  x.className = "aviso-cerrar";
  x.textContent = "Cerrar aviso";
  x.addEventListener("click", () => cont.replaceChildren());
  c.append(x);
  cont.append(c);
}

function boton(texto, clase, nombreIcono, accion) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "btn " + clase;
  if (nombreIcono) b.append(icono(nombreIcono));
  const t = document.createElement("span");
  t.textContent = texto;
  b.append(t);
  b.addEventListener("click", accion);
  return b;
}

// El servidor informa el peso en MB (PesoMB); los archivos pequeños se muestran en KB.
function pesoMB(mb) {
  return mb < 1 ? (mb * 1024).toFixed(1) + " KB" : mb.toFixed(1) + " MB";
}

function tamano(bytes) {
  if (bytes < 1024) return bytes + " B";
  if (bytes < 1048576) return (bytes / 1024).toFixed(1) + " KB";
  return (bytes / 1048576).toFixed(1) + " MB";
}

function fecha(iso) {
  const d = new Date(iso);
  return isNaN(d) ? "" : d.toLocaleDateString("es", { day: "numeric", month: "long", year: "numeric" });
}

/* ---------- vistas y pantallas ---------- */
function vista(nombre) {
  $("vista-login").hidden = nombre !== "login";
  $("vista-app").hidden = nombre !== "app";
  $("saltar").setAttribute("href", nombre === "login" ? "#contenido-login" : "#contenido-app");
}

function ir(pantalla) {
  for (const p of ["videos", "subir", "resultados"]) {
    $("pantalla-" + p).hidden = pantalla !== p;
    $("nav-" + p).setAttribute("aria-current", pantalla === p ? "page" : "false");
  }
  document.title = TITULOS[pantalla] + " · Videos de capacitación";
  window.scrollTo(0, 0);
  $("titulo-" + pantalla).focus({ preventScroll: true });   // los lectores de pantalla anuncian dónde está el usuario
  if (pantalla === "subir") actualizarPasoSubida();
}

function mostrarLogin(tipo, texto) {
  vista("login");
  document.title = "Entrar · Videos de capacitación";
  poner("error-login", "error", "");
  poner("msg-login", tipo, texto);
}

/* ---------- comunicación con el servidor ---------- */
function errorHttp(status, sesion) {
  const e = new Error(sesion ? "sesion" : "http");
  e.status = status;
  e.sesion = !!sesion;
  return e;
}

async function api(ruta, opciones) {
  let r;
  try {
    r = await fetch(ruta, Object.assign({ credentials: "same-origin" }, opciones));
  } catch (e) {
    throw errorHttp(0);
  }
  if (r.status === 401 && ruta !== "/api/sesion") {
    mostrarLogin("info", "Por seguridad, su sesión terminó. Escriba sus datos de nuevo para continuar.");
    throw errorHttp(401, true);
  }
  if (!r.ok) throw errorHttp(r.status);
  return r;
}

// Convierte los códigos del servidor en frases claras que dicen qué hacer.
function amable(e, contexto) {
  if (e.status === 0) {
    return contexto === "login"
      ? "No se pudo conectar con el servicio de inicio de sesión. Revise que su equipo esté conectado a la red de la empresa o avise al área de soporte."
      : "No hay conexión con el servidor. Revise que su equipo esté conectado a la red de la empresa e intente de nuevo.";
  }
  if (contexto === "login") {
    if (e.status === 401 || e.status === 422) return "El usuario o la contraseña no son correctos. Revíselos e intente de nuevo. Si es administrador, revise también el código de 6 números.";
    if (e.status === 423) return "Por seguridad, su cuenta quedó bloqueada unos minutos por varios intentos fallidos. Espere un momento e intente otra vez, o pida ayuda al administrador.";
    if (e.status >= 500) return "El sistema de acceso no está disponible en este momento. Intente en unos minutos o avise al área de soporte.";
  }
  if (contexto === "completar" && e.status === 400) return "Para completar la capacitación debe ver el video completo, sin saltar partes. Vuelva a verlo desde el principio.";
  if (e.status === 403) return "Su cuenta no tiene permiso para hacer esto. Si cree que es un error, hable con el administrador.";
  if (e.status === 413) return "El video es demasiado pesado. Elija un archivo más pequeño.";
  if (e.status === 400 && contexto === "subida") return "No se pudo subir el video. Compruebe que sea un archivo MP4 y que no sea demasiado pesado (normalmente hasta 50 MB).";
  if (e.status === 404) return "Ese video ya no existe. Pulse «Actualizar lista» para ver los videos actuales.";
  if (e.status === 503) return "El servicio de inicio de sesión no está disponible en este momento. Intente de nuevo en unos minutos o avise al área de soporte.";
  return "No se pudo completar la acción. Intente de nuevo.";
}

function fallo(e, contexto) {
  if (e.sesion) return;
  aviso("error", amable(e, contexto));
}

/* ---------- entrar y salir ---------- */
$("ver-clave").addEventListener("click", (ev) => {
  const campo = $("clave");
  const ver = campo.type === "password";
  campo.type = ver ? "text" : "password";
  ev.currentTarget.textContent = ver ? "Ocultar" : "Mostrar";
  ev.currentTarget.setAttribute("aria-pressed", ver ? "true" : "false");
});

$("es-admin").addEventListener("change", (ev) => {
  $("grupo-codigo").hidden = !ev.target.checked;
  if (!ev.target.checked) $("codigo").value = "";
  else $("codigo").focus();
});

function urlFastAPI() {
  const m = document.querySelector('meta[name="auth-url"]');
  return m ? m.content.replace(/\/+$/, "") : "";
}

// La contraseña viaja del navegador directo al servicio FastAPI: el servidor de videos nunca la recibe.
async function pedirTokenAFastAPI(cuerpo) {
  const base = urlFastAPI();
  if (!base) throw errorHttp(0);
  let r;
  try {
    r = await fetch(base + "/auth/login", { method: "POST", credentials: "omit", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cuerpo) });
  } catch (e) {
    throw errorHttp(0);
  }
  if (!r.ok) throw errorHttp(r.status);
  let datos;
  try { datos = await r.json(); } catch (e) { throw errorHttp(502); }
  if (!datos || !datos.token) throw errorHttp(502);
  return datos;
}

$("form-login").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  poner("error-login", "error", "");
  poner("msg-login", "info", "");
  const usuario = $("usuario").value.trim();
  const clave = $("clave").value;
  const codigo = $("codigo").value.trim();
  const admin = $("es-admin").checked;
  if (!usuario) { poner("error-login", "error", "Escriba su usuario. Es el nombre que le dio el administrador."); $("usuario").focus(); return; }
  if (!clave) { poner("error-login", "error", "Escriba su contraseña."); $("clave").focus(); return; }
  if (admin && !/^[0-9]{6}$/.test(codigo)) { poner("error-login", "error", "Escriba el código de 6 números que muestra su aplicación de verificación."); $("codigo").focus(); return; }

  const cuerpo = { usuario: usuario, clave: clave };
  if (admin && codigo) cuerpo.codigo = codigo;
  const btn = $("btn-entrar");
  btn.disabled = true;
  btn.textContent = "Entrando…";
  try {
    const datos = await pedirTokenAFastAPI(cuerpo);
    // Al servidor de videos solo se le entrega el token que FastAPI emitió (nunca la contraseña).
    await api("/api/sesion", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ token: datos.token }) });
    datos.token = "";
    $("clave").value = "";
    $("codigo").value = "";
    await iniciarApp();
  } catch (e) {
    if (!e.sesion) poner("error-login", "error", amable(e, "login"));
  } finally {
    btn.disabled = false;
    btn.textContent = "Entrar";
  }
});

$("salir").addEventListener("click", async () => {
  try { await fetch("/api/logout", { method: "POST", credentials: "same-origin" }); } catch (e) { /* se cierra igual */ }
  cerrarVideo();
  aviso("", "");
  estado.rol = "";
  estado.usuario = "";
  estado.porId = {};
  mostrarLogin("ok", "Cerró sesión correctamente. ¡Hasta pronto!");
  $("usuario").focus();
});

/* ---------- lista de videos ---------- */
function cerrarVideo() {
  const v = $("video");
  v.pause();
  v.removeAttribute("src");
  v.load();
  $("reproductor").hidden = true;
  estado.videoActual = "";
}

function ver(v) {
  estado.videoActual = v.id;
  $("titulo-video").textContent = v.titulo;
  actualizarEstadoVideo();
  $("video").src = "/videos/" + encodeURIComponent(v.id);
  $("reproductor").hidden = false;
  $("reproductor").scrollIntoView({ behavior: "smooth", block: "start" });
  $("titulo-video").focus({ preventScroll: true });
}

function confirmarEliminar(v) {
  return new Promise((resolve) => {
    const dlg = $("dlg-eliminar");
    if (typeof dlg.showModal !== "function") {
      resolve(window.confirm("¿Eliminar «" + v.titulo + "»? Esta acción no se puede deshacer."));
      return;
    }
    $("dlg-titulo-video").textContent = v.titulo;
    dlg.returnValue = "no";
    dlg.addEventListener("close", () => resolve(dlg.returnValue === "si"), { once: true });
    dlg.showModal();
  });
}

async function eliminar(v) {
  if (!(await confirmarEliminar(v))) return;
  try {
    await api("/videos/" + encodeURIComponent(v.id), { method: "DELETE" });
    if (estado.videoActual === v.id) cerrarVideo();
    aviso("ok", "Listo: el video «" + v.titulo + "» se eliminó.");
    await cargarLista("");
  } catch (e) { fallo(e); }
}

function pintarChips() {
  const cont = $("chips");
  cont.replaceChildren();
  const crear = (texto, valor) => {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "chip";
    b.textContent = texto;
    b.setAttribute("aria-pressed", estado.filtro === valor ? "true" : "false");
    b.addEventListener("click", async () => {
      try { await cargarLista(valor); } catch (e) { fallo(e); }
    });
    cont.append(b);
  };
  if (estado.categorias.length < 2 && !estado.filtro) return;   // con una sola categoría no hace falta filtrar
  crear("Todos", "");
  for (const c of estado.categorias) crear(c, c);
}

function pintarVideos(videos) {
  const lista = $("lista");
  lista.replaceChildren();
  const admin = estado.rol === "administrador";
  $("vacio").hidden = videos.length > 0;
  if (videos.length === 0) {
    $("vacio-texto").textContent = estado.filtro
      ? "No hay videos en la categoría «" + estado.filtro + "». Pulse «Todos» para ver todos los videos."
      : admin
        ? "Todavía no hay videos. Pulse «Subir video» en el menú para agregar el primero."
        : "Todavía no hay videos. Cuando el administrador suba uno, aparecerá aquí.";
  }
  $("conteo").textContent = videos.length === 0 ? "" : videos.length === 1 ? "Hay 1 video disponible." : "Hay " + videos.length + " videos disponibles.";

  for (const v of videos) {
    const tarjeta = document.createElement("article");
    tarjeta.className = "video";
    tarjeta.setAttribute("aria-label", v.titulo);

    const imagen = document.createElement("div");
    imagen.className = "video-imagen";
    imagen.append(icono("film"));

    const cuerpo = document.createElement("div");
    cuerpo.className = "video-cuerpo";
    const h = document.createElement("h3");
    h.textContent = v.titulo;
    const et = document.createElement("span");
    et.className = "etiqueta";
    et.textContent = v.categoria;
    cuerpo.append(h, et);
    if (!admin) {                                          // el administrador sube las capacitaciones: no se evalúa
      cuerpo.append(insignia(v.completado ? "ok" : "pendiente", v.completado ? "check" : "info",
        v.completado ? "Capacitación completada" + (v.completado_en ? " el " + fecha(v.completado_en) : "") : "Pendiente: aún no la completa"));
    }
    if (v.descripcion) {
      const d = document.createElement("p");
      d.className = "video-desc";
      d.textContent = v.descripcion;
      cuerpo.append(d);
    }
    const meta = document.createElement("p");
    meta.className = "video-meta";
    meta.textContent = [duracion(v.duracion_seg), pesoMB(v.peso_mb), "Subido por " + v.subido_por, fecha(v.fecha)].filter(Boolean).join(" · ");
    cuerpo.append(meta);

    const acc = document.createElement("div");
    acc.className = "video-acciones";
    const bVer = boton("Ver video", "primario", "play", () => ver(v));
    bVer.setAttribute("aria-label", "Ver video: " + v.titulo);
    const dl = document.createElement("a");
    dl.className = "btn secundario";
    dl.href = "/videos/" + encodeURIComponent(v.id) + "/descargar";
    dl.append(icono("download"));
    const dlt = document.createElement("span");
    dlt.textContent = "Descargar";
    dl.append(dlt);
    dl.setAttribute("aria-label", "Descargar: " + v.titulo);
    dl.addEventListener("click", () => aviso("ok", "La descarga de «" + v.titulo + "» comenzó. Búsquela en la carpeta «Descargas» de su equipo."));
    acc.append(bVer, dl);
    if (admin) {
      const bDel = boton("Eliminar", "peligro", "trash", () => eliminar(v));
      bDel.setAttribute("aria-label", "Eliminar: " + v.titulo);
      acc.append(bDel);
    }
    cuerpo.append(acc);
    tarjeta.append(imagen, cuerpo);
    lista.append(tarjeta);
  }
}

async function cargarLista(cat) {
  estado.filtro = cat || "";
  $("conteo").textContent = "Cargando videos…";
  const r = await api("/videos" + (cat ? "?categoria=" + encodeURIComponent(cat) : ""));
  const videos = await r.json();
  for (const v of videos) estado.porId[v.id] = v;
  if (!cat) {
    estado.porId = {};
    for (const v of videos) estado.porId[v.id] = v;
    pintarAvance(videos);
    estado.categorias = Array.from(new Set(videos.map((v) => v.categoria))).sort((a, b) => a.localeCompare(b, "es"));
    const dl = $("lista-categorias");
    dl.replaceChildren();
    for (const c of estado.categorias) { const o = document.createElement("option"); o.value = c; dl.append(o); }
  }
  pintarChips();
  pintarVideos(videos);
}

$("actualizar").addEventListener("click", async () => {
  try {
    await cargarLista(estado.filtro);
    aviso("ok", "La lista está actualizada.");
  } catch (e) { fallo(e); }
});
$("cerrar-video").addEventListener("click", () => { cerrarVideo(); $("titulo-videos").focus(); });

/* ---------- subir un video ---------- */
function actualizarPasoSubida() {
  const hayArchivo = $("archivo").files.length > 0;
  const hayTitulo = $("titulo").value.trim() !== "";
  const p = $("paso-subir");
  p.replaceChildren();
  const fuerte = document.createElement("strong");
  fuerte.textContent = hayArchivo && hayTitulo ? "Todo listo:" : "Siguiente paso:";
  p.append(fuerte, " " + (!hayArchivo ? "elija el archivo del video (paso 1)." : !hayTitulo ? "escriba un título para el video (paso 2)." : "pulse «Subir video»."));
}

function errorCampo(campo, texto) {
  const e = $("err-" + campo);
  e.textContent = texto;
  e.hidden = false;
  $(campo).setAttribute("aria-invalid", "true");
}

function limpiarErrores() {
  for (const campo of ["archivo", "titulo"]) {
    $("err-" + campo).hidden = true;
    $("err-" + campo).textContent = "";
    $(campo).removeAttribute("aria-invalid");
  }
}

$("archivo").addEventListener("change", () => {
  const f = $("archivo").files[0];
  $("archivo-info").textContent = f ? "Archivo elegido: " + f.name + " (" + tamano(f.size) + ")" : "";
  limpiarErrores();
  actualizarPasoSubida();
});
$("titulo").addEventListener("input", () => {
  if ($("titulo").value.trim()) { $("err-titulo").hidden = true; $("titulo").removeAttribute("aria-invalid"); }
  actualizarPasoSubida();
});

$("nav-videos").addEventListener("click", () => { ir("videos"); });
$("nav-subir").addEventListener("click", () => { aviso("", ""); ir("subir"); });
$("cancelar-subida").addEventListener("click", () => { $("form-subida").reset(); $("archivo-info").textContent = ""; limpiarErrores(); ir("videos"); });

$("form-subida").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  limpiarErrores();
  const f = ev.target;
  const archivo = $("archivo").files[0];
  const titulo = $("titulo").value.trim();
  let primero = null;
  if (!archivo) { errorCampo("archivo", "Falta elegir el video. Pulse «Seleccionar archivo» y busque un video MP4 en su equipo."); primero = $("archivo"); }
  else if (!/\.mp4$/i.test(archivo.name)) { errorCampo("archivo", "El archivo debe ser un video MP4 (su nombre termina en .mp4). Elija otro archivo."); primero = $("archivo"); }
  if (!titulo) { errorCampo("titulo", "Falta el título. Escriba un nombre corto, por ejemplo: Normas de seguridad en el taller."); primero = primero || $("titulo"); }
  if (primero) { primero.focus(); return; }

  const datos = new FormData(f);                       // mismos campos que antes: archivo, titulo, categoria, descripcion
  if (!(datos.get("categoria") || "").trim()) datos.set("categoria", "general");
  const btn = $("btn-subir");
  const textoOriginal = btn.querySelector("span").textContent;
  btn.disabled = true;
  btn.querySelector("span").textContent = "Subiendo… por favor espere";
  f.setAttribute("aria-busy", "true");
  try {
    await api("/videos", { method: "POST", body: datos });
    f.reset();
    $("archivo-info").textContent = "";
    ir("videos");
    aviso("ok", "¡Listo! El video «" + titulo + "» se subió correctamente y ya aparece en la lista.");
    await cargarLista("");
  } catch (e) { fallo(e, "subida"); }
  finally {
    btn.disabled = false;
    btn.querySelector("span").textContent = textoOriginal;
    f.removeAttribute("aria-busy");
  }
});

/* ---------- avance del empleado ---------- */
function duracion(seg) {
  if (!seg || seg <= 0) return "";
  if (seg < 60) return "Dura " + Math.round(seg) + (Math.round(seg) === 1 ? " segundo" : " segundos");
  const min = Math.round(seg / 60);
  return "Dura " + min + (min === 1 ? " minuto" : " minutos");
}

function pintarAvance(videos) {
  if (estado.rol === "administrador") { $("avance").hidden = true; return; }
  const total = videos.length;
  const hechos = videos.filter((v) => v.completado).length;
  $("avance").hidden = total === 0;
  if (total === 0) return;
  $("avance-texto").textContent = hechos === total
    ? "¡Felicitaciones! Completó todas las capacitaciones (" + hechos + " de " + total + ")."
    : "Ha completado " + hechos + " de " + total + (total === 1 ? " capacitación." : " capacitaciones.");
  $("avance-barra").max = total;
  $("avance-barra").value = hechos;
}

function actualizarEstadoVideo() {
  const v = estado.porId[estado.videoActual];
  const p = $("estado-video");
  if (estado.rol === "administrador") {
    p.textContent = "Está viendo este video como administrador: su avance no se registra.";
    p.className = "estado-video";
  } else if (v && v.completado) {
    p.textContent = "✔ Capacitación completada" + (v.completado_en ? " el " + fecha(v.completado_en) : "") + ".";
    p.className = "estado-video hecho";
  } else {
    p.textContent = "Para completar esta capacitación, mire el video hasta el final sin saltar partes.";
    p.className = "estado-video";
  }
}

// Al terminar el video se avisa al servidor, que comprueba que realmente haya pasado el tiempo.
$("video").addEventListener("ended", async () => {
  const v = estado.porId[estado.videoActual];
  if (!v || estado.rol === "administrador") return;
  if (v.completado) { aviso("info", "Ya había completado esta capacitación. ¡Bien hecho!"); return; }
  try {
    await api("/videos/" + encodeURIComponent(v.id) + "/completar", { method: "POST" });
    aviso("ok", "¡Felicitaciones! Completó la capacitación «" + v.titulo + "». Quedó registrado en el sistema.");
    await cargarLista("");
    actualizarEstadoVideo();
  } catch (e) { fallo(e, "completar"); }
});

/* ---------- resultados (administrador) ---------- */
const ESTADO_EMPLEADO = { completo: ["ok", "check", "Completó todo"], en_progreso: ["proceso", "info", "En progreso"], pendiente: ["falta", "alert", "Pendiente"] };
const ESTADO_VIDEO = { completado: ["ok", "check"], en_progreso: ["proceso", "info"], sin_empezar: ["falta", "alert"] };
const FILTROS = [["todos", "Todos"], ["pendiente", "Pendientes"], ["en_progreso", "En progreso"], ["completo", "Completaron"]];
const res = { reporte: null, filtro: "todos", vista: "personas" };

function fechaHora(iso) {
  const d = new Date(iso);
  return isNaN(d) ? "" : d.toLocaleString("es", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
}

function insignia(clase, nombreIcono, texto) {
  const s = document.createElement("span");
  s.className = "insignia " + clase;
  s.append(icono(nombreIcono));
  const t = document.createElement("span");
  t.textContent = texto;
  s.append(t);
  return s;
}

function cifraGrande(numero, etiqueta, clase) {
  const d = document.createElement("div");
  d.className = "cifra-grande " + clase;
  const b = document.createElement("b");
  b.textContent = String(numero);
  const s = document.createElement("span");
  s.textContent = etiqueta;
  d.append(b, s);
  return d;
}

// Texto de lo que hizo un empleado en un video.
function detalleVideo(a) {
  if (a.estado === "completado") return "Completó «" + a.titulo + "» el " + fechaHora(a.completado_en);
  if (a.estado === "en_progreso") return "Empezó «" + a.titulo + "» el " + fechaHora(a.primer_inicio) + " y no lo terminó";
  return "Aún no ve «" + a.titulo + "»";
}

function pintarPersonas(rep) {
  const cuerpo = $("cuerpo-personas");
  cuerpo.replaceChildren();
  const lista = res.filtro === "todos" ? rep.empleados : rep.empleados.filter((e) => e.estado === res.filtro);
  $("tabla-personas").parentElement.hidden = lista.length === 0;
  $("vacio-personas").hidden = lista.length > 0;
  if (lista.length === 0) {
    $("vacio-personas").textContent = rep.empleados.length === 0
      ? (rep.resumen.videos === 0 ? "Todavía no hay videos publicados. Suba uno desde «Subir video»." : "Todavía no hay empleados para mostrar.")
      : "Ningún empleado está en esta situación.";
    return;
  }
  for (const e of lista) {
    const fila = cuerpo.insertRow();
    const th = document.createElement("th");
    th.scope = "row";
    th.textContent = e.usuario;
    fila.append(th);
    const [clase, ic, texto] = ESTADO_EMPLEADO[e.estado];
    fila.insertCell().append(insignia(clase, ic, texto));
    const av = fila.insertCell();
    const caja = document.createElement("div");
    caja.className = "avance-celda";
    const t = document.createElement("span");
    t.textContent = e.completados + " de " + e.total + (e.total === 1 ? " video" : " videos");
    const barra = document.createElement("progress");
    barra.max = Math.max(e.total, 1);
    barra.value = e.completados;
    barra.setAttribute("aria-label", e.completados + " de " + e.total + " videos completados por " + e.usuario);
    caja.append(t, barra);
    av.append(caja);
    const det = fila.insertCell();
    const ul = document.createElement("ul");
    ul.className = "lista-estado";
    for (const a of e.videos) {
      const [c, i] = ESTADO_VIDEO[a.estado];
      const li = document.createElement("li");
      li.className = c;
      li.append(icono(i));
      const sp = document.createElement("span");
      sp.textContent = detalleVideo(a);
      li.append(sp);
      ul.append(li);
    }
    det.append(ul);
  }
}

function grupo(titulo, clase, nombres) {
  const g = document.createElement("div");
  g.className = "grupo";
  const h = document.createElement("h4");
  h.textContent = titulo + (nombres === null ? "" : " (" + nombres.length + ")");
  g.append(h);
  const caja = document.createElement("div");
  caja.className = "nombres";
  if (nombres === null) {
    const p = document.createElement("span");
    p.className = "nadie";
    p.textContent = "No disponible: no se pudo consultar la lista de empleados.";
    caja.append(p);
  } else if (nombres.length === 0) {
    const p = document.createElement("span");
    p.className = "nadie";
    p.textContent = "Nadie por ahora.";
    caja.append(p);
  } else {
    for (const n of nombres) {
      const s = document.createElement("span");
      s.className = "nombre";
      s.textContent = n;
      caja.append(s);
    }
  }
  g.append(caja);
  return g;
}

function pintarVideosResultados(rep) {
  const cont = $("res-videos");
  cont.replaceChildren();
  if (rep.videos.length === 0) {
    const p = document.createElement("p");
    p.className = "tarjeta vacio";
    p.textContent = "Todavía no hay videos publicados. Suba uno desde «Subir video».";
    cont.append(p);
    return;
  }
  for (const v of rep.videos) {
    const art = document.createElement("article");
    art.className = "tarjeta res-video";
    const h = document.createElement("h3");
    h.textContent = v.titulo;
    const et = document.createElement("span");
    et.className = "etiqueta";
    et.textContent = [v.categoria, duracion(v.duracion_seg)].filter(Boolean).join(" · ");
    art.append(h, et,
      grupo("✔ Completaron", "ok", v.personas.filter((p) => p.estado === "completado").map((p) => p.usuario)),
      grupo("Lo empezaron y no lo terminaron", "proceso", v.personas.filter((p) => p.estado === "en_progreso").map((p) => p.usuario)),
      grupo("Aún no lo ven", "falta", v.sin_empezar));
    cont.append(art);
  }
}

function pintarResultados() {
  const rep = res.reporte;
  if (!rep) return;
  $("resumen-resultados").textContent = (rep.empleados_registrados === null
    ? "No se pudo consultar la lista de empleados: solo aparecen las personas que ya vieron algún video. " : "")
    + "Solo se cuenta a los empleados (los administradores no se evalúan). Actualizado: " + fechaHora(rep.generado) + ".";

  const c = $("cifras-resumen");
  c.replaceChildren(
    cifraGrande(rep.empleados_registrados === null ? "—" : rep.empleados_registrados, "Empleados registrados", "neutra"),
    cifraGrande(rep.resumen.completaron_todo, "Completaron todo", "ok"),
    cifraGrande(rep.resumen.en_progreso, "En progreso", "proceso"),
    cifraGrande(rep.resumen.sin_empezar, "Aún no empiezan", "falta"));

  const filtros = $("filtro-estado");
  filtros.replaceChildren();
  for (const [valor, texto] of FILTROS) {
    const n = valor === "todos" ? rep.empleados.length : rep.empleados.filter((e) => e.estado === valor).length;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "chip";
    b.textContent = texto + " (" + n + ")";
    b.setAttribute("aria-pressed", res.filtro === valor ? "true" : "false");
    b.addEventListener("click", () => { res.filtro = valor; pintarResultados(); });
    filtros.append(b);
  }
  pintarPersonas(rep);
  pintarVideosResultados(rep);
  $("res-personas").hidden = res.vista !== "personas";
  $("res-videos").hidden = res.vista !== "videos";
  $("ver-personas").setAttribute("aria-pressed", res.vista === "personas" ? "true" : "false");
  $("ver-videos").setAttribute("aria-pressed", res.vista === "videos" ? "true" : "false");
}

async function cargarResultados() {
  $("resumen-resultados").textContent = "Cargando resultados…";
  const r = await api("/reportes/capacitacion");
  res.reporte = await r.json();
  pintarResultados();
}

$("ver-personas").addEventListener("click", () => { res.vista = "personas"; pintarResultados(); });
$("ver-videos").addEventListener("click", () => { res.vista = "videos"; pintarResultados(); });
$("nav-resultados").addEventListener("click", async () => {
  aviso("", "");
  ir("resultados");
  try { await cargarResultados(); } catch (e) { fallo(e); }
});
$("actualizar-resultados").addEventListener("click", async () => {
  try { await cargarResultados(); aviso("ok", "Los resultados están actualizados."); } catch (e) { fallo(e); }
});

/* ---------- inicio ---------- */
async function iniciarApp() {
  const r = await api("/api/yo");
  const s = await r.json();
  estado.rol = s.rol;
  estado.usuario = s.usuario;
  const admin = s.rol === "administrador";
  $("quien-nombre").textContent = s.usuario;
  $("quien-rol").textContent = ROLES[s.rol] || s.rol;
  $("nav-subir").hidden = !admin;
  $("nav-resultados").hidden = !admin;
  TITULOS.videos = admin ? "Videos de capacitación" : "Mis videos";
  $("titulo-videos").textContent = TITULOS.videos;
  $("nav-videos").querySelector("span").textContent = admin ? "Videos" : "Mis videos";
  $("explica-videos").textContent = admin
    ? "Aquí están los videos de capacitación que usted publica. Puede verlos y descargarlos; su avance no se registra porque no necesita capacitarse."
    : "Aquí están los videos de capacitación de la empresa. Puede mirarlos en pantalla o guardarlos en su equipo.";                      // solo comodidad: el servidor vuelve a comprobar el rol
  $("paso-videos").replaceChildren();
  const fuerte = document.createElement("strong");
  fuerte.textContent = "Siguiente paso:";
  $("paso-videos").append(fuerte, admin
    ? " pulse «Ver video» para mirar uno, o «Subir video» en el menú para agregar uno nuevo."
    : " pulse «Ver video» en el que quiera mirar.");
  poner("msg-login", "info", "");
  poner("error-login", "error", "");
  aviso("", "");
  vista("app");
  ir("videos");
  await cargarLista("");
}

// Al abrir la página: si ya hay una sesión válida se entra directo.
(async () => {
  try {
    const r = await fetch("/api/yo", { credentials: "same-origin" });
    if (r.ok) { await iniciarApp(); return; }
  } catch (e) { /* sin conexión: se muestra la pantalla de entrada */ }
  vista("login");
})();
