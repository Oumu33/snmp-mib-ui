[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | **Español** | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — Plataforma de monitorización SNMP

**Una plataforma de monitorización SNMP con MIB/OID como elementos de primera clase.**

Alta y recopilación de dispositivos, despliegue y entrega de configuración de componentes de monitorización por doble canal (systemd / Docker), despliegue de clústeres, un gráfico de relaciones y síntesis de salud: desde importar un MIB de un fabricante hasta ver gráficos en Grafana, sin escribir a mano ni una sola línea de configuración de recopilación. Los 29 componentes registrados son desplegables (Topology Exporter y Redfish Exporter usan el canal systemd y están registrados como pendientes de calibración en producción); topology y redfish-exporter se ejecutan mediante systemd (artefactos oficiales registrados y verificados con despliegues reales; no existe imagen oficial de Docker, cerrado según la política).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![Gráfico de relaciones](docs/images/graph.png)

*Gráfico de relaciones (la página principal): un gráfico de componentes generado automáticamente a partir de despliegues, enlaces y estado de recopilación reales. Quién recopila a quién, quién escribe en qué almacenamiento y qué enlaces son desconocidos, de un vistazo. Lo desconocido nunca se pinta de verde.*

## Cómo funciona

![Arquitectura](docs/images/architecture.svg)

1. **Alta y selección**: registra dispositivos y credenciales e importa MIB de fabricantes. La selección de OID usa por defecto el análisis directo del MIB; la asignación semántica solo mejora, nunca bloquea.
2. **Medir primero, generar después**: el asistente de configuración prueba cada OID contra el dispositivo real; solo se seleccionan los OID que devuelven valores. Los OID defectuosos se conservan o se descartan explícitamente: si no superan la prueba, no se genera configuración a partir de ellos.
3. **Generar la configuración**: tres motores generan snmp.yml y la configuración de scrape de vmagent en pareja, según la selección y los enlaces. El destino de escritura se escribe en la propia configuración, no se oculta en flags de despliegue.
4. **Fusionar, entregar, desplegar**: las configuraciones se fusionan, nunca se sobrescriben. Los 29 componentes registrados se despliegan mediante systemd / Docker; el Agent del host solo escribe archivos, recarga e informa por orden.
5. **Graficar y sintetizar**: el constructor de paneles configura automáticamente los gráficos por semántica y los entrega a Grafana; la plataforma sondea continuamente componentes y fuentes de datos y sintetiza la vista general y el gráfico de relaciones.

## Capturas de pantalla

### Vista general de la plataforma

![Vista general de la plataforma](docs/images/overview.png)

*Contadores globales, paneles de salud y despliegues/anomalías recientes en una sola pantalla, todo sintetizado a partir de sondeos en vivo, con la marca de tiempo de los datos en la parte superior.*

### Gráfico de relaciones

![Gráfico de relaciones](docs/images/graph.png)

*Capa de componentes / capa de topología de dispositivos / capa de superposición; cada arista corresponde a un enlace o relación de recopilación real.*

### Asistente de despliegue

![Asistente de despliegue](docs/images/deploy-wizard.png)

*Elige componentes, versiones, hosts y modo, y confirma el archivo de configuración en el editor renderizado antes de crear la orden.*

### Asistente de generación de configuración

![Asistente de generación de configuración](docs/images/config-gen.png)

*Ocho pasos hasta la generación: resumen, resultados de validación y vista previa completa de snmp.yml en una sola pantalla; la entrega llega después de guardar la versión.*

### Despliegue de clústeres

![Despliegue de clústeres](docs/images/cluster.png)

*Elige hosts, asigna roles y crea la orden en una sola pantalla; el estado del grupo sigue solo la verificación en vivo, y la reversión se marca solo tras comprobaciones reales de parada y vaciado.*

### Constructor de paneles

![Constructor de paneles](docs/images/panel-builder.png)

*Elige una fuente de datos y dispositivos, marca algunas métricas y obtén gráficos reales (agregado / top 10 / lista / muro de estado) al momento, y luego entrégalos a Grafana.*

> Política de interfaz despejada: la documentación de uso vive en este README; la interfaz conserva solo las operaciones en sí, sin muros de texto explicativo: las páginas conservan solo etiquetas de campo, títulos de paso y consejos ⓘ que se abren con un clic.

## Despliegue

### Opción 1: Docker (recomendado)

Un contenedor sirve tanto la interfaz como la API en el puerto 3001; los datos viven en el volumen con nombre `mibui-data`.

La imagen se publica en Alibaba Cloud Container Registry (cómodo para descargar desde China). Elige el comando para la arquitectura de tu máquina y ejecútalo directamente (no hace falta clonar el repositorio):

**x86_64 (amd64, PC / servidor típico):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / servidor ARM / Apple Silicon):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```

Users in China can use the Alibaba Cloud mirror (`registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui`), x86_64 / ARM64:

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```


Nota: `latest` / `v3.0.0` son manifiestos multiarquitectura; Docker también descargará automáticamente la arquitectura correcta. Las etiquetas versionadas por arquitectura funcionan igual: `v3.0.0-amd64`, `v3.0.0-arm64`.

O usa compose (guarda lo siguiente como `docker-compose.yml` y luego `docker compose up -d`):

```yaml
services:
  snmp-mib-ui:
    image: evans743/snmp-mib-ui:latest
    container_name: snmp-mib-ui
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - mibui-data:/app/data
    environment:
      TZ: Asia/Shanghai
volumes:
  mibui-data:
```

Para compilar localmente: clona este repositorio, comenta la línea `image:` en `docker-compose.yml`, descomenta `build: .` y luego `docker compose up -d --build`.

Abre `http://<host>:3001`. El primer arranque ejecuta un asistente de dos pasos: establecer la clave maestra → crear la cuenta de administrador y luego iniciar sesión. Los datos persisten en el volumen `mibui-data` (`/app/data` en el contenedor, incluidos `platform.db`, la clave maestra `master.key`, copias de seguridad y artefactos de despliegue); reiniciar/actualizar el contenedor conserva los datos. `docker compose down` conserva el volumen; solo `docker compose down -v` lo borra.

Variables de entorno opcionales (en la sección `environment` de `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: URL base de VictoriaMetrics (fuente de evidencia para los veredictos de despliegue), por defecto `http://127.0.0.1:8428`; si VM se ejecuta en el host, usa `http://host.docker.internal:8428`.
- `TZ`: zona horaria; por defecto la del ajuste de la imagen, `Asia/Shanghai` en el ejemplo de compose.

Para cambiar el puerto, edita el lado izquierdo de `ports` en `docker-compose.yml` (p. ej. `"8080:3001"`).

### Opción 2: Compilar desde el código fuente

Requiere Go 1.26 y Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Abre `http://<host>:3001` y completa los mismos dos pasos del primer arranque. Los datos viven en `data/` bajo el directorio de ejecución (`platform.db`, clave maestra, copias de seguridad, artefactos): haz copia de todo el directorio. La dirección de escucha, las rutas de datos, etc. se ajustan en `configs/server.yaml`.

## Documentación de funciones

<details>
<summary><b>Documentación de funciones (haz clic para expandir todas las secciones)</b></summary>

### Contenido

- [Gráfico de relaciones (/)](#sec-graph)
- [Asistente de despliegue (/deploy-wizard)](#sec-deploy-wizard)
- [Enlace de componentes con un clic (paso de configuración del asistente de despliegue)](#sec-links)
- [Gestión de configuración (/config-management)](#sec-config-management)
- [Asistente de generación de configuración (/config) — tres motores, ocho pasos](#sec-config-gen)
- [Vista general de la plataforma (/overview)](#sec-overview)
- [Centro de despliegue (/deploy-center)](#sec-deploy-center)
- [Despliegue de clústeres (/cluster-deploy)](#sec-cluster)
- [Despliegue en grupo de Nightingale (clave de componente: nightingale)](#sec-nightingale)
- [Hosts y detalle de host (/hosts)](#sec-hosts)
- [Dispositivos (/devices)](#sec-devices)
- [Registro de componentes y versiones (paso 2 del asistente de despliegue)](#sec-components)
- [Prometheus (clave de componente: prometheus)](#sec-prometheus)
- [Categraf (clave de componente: categraf)](#sec-categraf)
- [Paquete de paneles de componentes de la plataforma de Grafana (entregado automáticamente con grafana)](#sec-grafana-pack)
- [Credenciales (/credentials)](#sec-credentials)
- [Biblioteca MIB y árbol OID (/mib-library, /mib-oid)](#sec-mib)
- [Activos de plantilla (retirado)](#sec-templates)
- [Calidad de recopilación (/quality)](#sec-quality)
- [Registros (/logs)](#sec-logs)
- [Centro de eventos (/events)](#sec-events)
- [Auditoría (/audit)](#sec-audit)
- [Centro de tareas y detalle de tarea (/tasks)](#sec-tasks)
- [Primer arranque (/setup)](#sec-setup)
- [Ajustes (/settings)](#sec-settings)
- [Copia de seguridad y restauración (página de ajustes)](#sec-backup)
- [Herramienta de relleno de digest de versiones (comando de operaciones)](#sec-version-tool)
- [Fuentes de datos (página «Fuentes de datos» del grupo Ops)](#sec-datasources)
- [Constructor de paneles (página «Constructor de paneles» del grupo Ops)](#sec-panel-builder)
- [Cuatro colores de estado](#sec-states)

Cada sección está contraída por defecto; haz clic para leerla completa.

<a id="sec-graph"></a>
<details>
<summary><b>Gráfico de relaciones (/)</b></summary>



- Haz clic en un nodo / arista / grupo de hosts para ver detalles; gris = estado desconocido, y lo desconocido nunca se pinta de verde.
- Las aristas proceden de registros reales: las relaciones de despliegue de instancias y los enlaces guardados por el «enlace de componentes con un clic» forman el gráfico automáticamente. Cuando un par se desinstala o su dirección cambia, la arista y el enlace se marcan como obsoletos con un motivo, nunca se conservan en silencio.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Asistente de despliegue (/deploy-wizard)</b></summary>



- Seis pasos: elegir componentes → elegir versiones → elegir hosts → modo de despliegue → archivos de configuración → vista previa y orden. La ejecución del despliegue está abierta.
- El paso de versión usa el VersionPicker de toda la plataforma: selecciona desde un desplegable, sin escribir números de versión a mano. Las opciones son versiones bloqueadas con evidencia en el registro de versiones (versión + fuente oficial + sha256, alineadas con el libro de prep); los conjuntos vacíos se muestran tal cual.
- El paso de configuración muestra la salida completa de configgen, editable mediante el canal de borradores de la plataforma con validación; es la misma fila de config_versions fijada por la orden: el frontend nunca monta su propia copia.
- La clave de idempotencia de la orden es el hash del plan; dry_run es una comprobación previa real, execute es ejecución real.
- Modo plantilla (casilla en el paso de hosts): no elijas ningún host y genera una configuración «versión plantilla, no vinculada a ningún host» a partir de los valores por defecto de la plataforma, para previsualizar/editar primero la plantilla. Las versiones plantilla no pueden entregarse directamente; activarlo borra los hosts marcados, y marcar cualquier host sale del modo plantilla.
- Registro de artefactos de ejecución: los componentes systemd deben registrar artefactos locales uno a uno (las rutas deben estar dentro del directorio de artefactos de la plataforma); para componentes en modo docker la imagen es el artefacto (verificada contra el digest bloqueado), sin necesidad de registro.
- Las órdenes dry_run no escriben nada en disco (el paso de configuración muestra skipped explícitamente); la conciliación de hash en disco aparece en el recibo de la orden de ejecución.
- Paso de componentes: marcar un componente incluye automáticamente todas las dependencias; negarse a incluir dependencias cuando faltan queda bloqueado por la API de vista previa.
- Paso de hosts: solo son seleccionables los hosts dados de alta; los hosts no dados de alta/retirados quedan bloqueados.
- Paso de modo: por componente, elige systemd o docker; modos distintos significan planes distintos. Las imágenes Docker se despliegan mediante compose contra el digest bloqueado. «Detectar Docker» sondea en vivo y escribe el resultado en el registro del host, y las comprobaciones previas al despliegue vuelven a sondear.
- Paso de vista previa/orden: las órdenes de instalación llevan la versión fijada en el paso de configuración: los componentes no modificados usan el original generado, los modificados usan el borrador validado.
- El paso de componentes es una cuadrícula de mosaicos: todos los componentes en una pantalla (solo nombres), haz clic en un mosaico para alternar; los componentes no registrados se muestran como mosaicos deshabilitados.
- Aceleración de descarga de imágenes (dos capas): ① prefijo de imagen (Ajustes «Aceleración de descarga de imágenes», solo administradores): el registro oficial es siempre el predeterminado y la fuente de verdad; puedes establecer un prefijo de registro espejo, o dejarlo vacío para descargas oficiales directas. Con un prefijo, las descargas prueban primero el prefijo y siguen verificando contra el digest bloqueado (no coincide = rechazo); si el prefijo falla o el digest no coincide, vuelve automáticamente a la fuente oficial. La plataforma no incluye direcciones de espejos públicos integradas. ② precalentamiento de la orden: después de crear una orden de despliegue de ejecución, la plataforma predescarga las imágenes que necesita, por digest bloqueado, en cada host de destino, para que el paso formal de despliegue acierte localmente. Los resultados del precalentamiento se registran en los eventos de tarea de la orden; un fallo de precalentamiento no bloquea la orden (el paso formal vuelve a descargar por sí mismo); las órdenes de comprobación previa dry_run no precalientan.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Enlace de componentes con un clic (paso de configuración del asistente de despliegue)</b></summary>


- Los campos que necesitan la dirección de un par en la configuración (el tipo «siguiente salto» en el panel derecho del asistente) ya no necesitan rellenarse a mano: bajo el campo, «Enlazar componente desplegado» enumera los pares ya desplegados en la plataforma (componente @ host + la dirección completa que se escribirá). Marca uno y haz clic en «Guardar enlace y reescribir configuración»; la plataforma monta la dirección a partir del host y el puerto registrado del par y reescribe la configuración por completo. Luego guarda el borrador, valida y crea la orden como siempre, sin tocar el archivo de configuración.
- Solo son seleccionables pares en estado en ejecución; los pares con estado anormal o endpoints ausentes (host sin IP de gestión, componente sin puerto registrado) aparecen atenuados con motivos. Campos de selección múltiple: escritura remota de vmagent (varios pares, varios flags), storageNode de vminsert/vmselect (unidos por comas); el resto son de selección única.
- Los pares enlazados se enumeran bajo el campo y pueden desenlazarse uno a uno: tras desenlazar, la configuración se reescribe a partir de los pares restantes; desenlazar todos restaura el valor previo al enlace.
- Los enlaces se guardan y entran automáticamente en el gráfico de relaciones (aristas de enlace). Cuando un par cambia de host/puerto o se desinstala, el enlace antiguo se marca como «dirección cambiada / par desaparecido» en lugar de seguir apuntando en silencio a la dirección antigua: vuelve a marcar y guardar para actualizar la configuración a la dirección actual.
- El enlace es por un solo host: con varios hosts seleccionados en el asistente, despliega primero por host y luego enlaza en un asistente de un solo host.
- Campos enlazables actualmente: remote_write de vmagent/alloy (pares vmauth, victoria-metrics, vminsert), salida de telegraf (victoria-metrics, vmauth), push de promtail (loki, victoria-logs), storageNode de vminsert/vmselect (vmstorage).
- La escritura remota de vmagent es la excepción (enlace de tipo flag): vmagent solo respeta los flags de arranque y su analizador de configuración de scrape rechaza explícitamente una sección remote_write: el enlace solo se guarda, el archivo de configuración no se toca, y al desplegar con docker la plataforma genera flags -remoteWrite.url a partir de los enlaces en los argumentos del contenedor; tras cambiar enlaces, vuelve a desplegar vmagent para aplicarlos. El estado del enlace alimenta el hash del plan, de modo que volver a ordenar tras un cambio de enlace no queda absorbido por la repetición idempotente. En el canal systemd, los flags de vmagent viven en el archivo unit; esto seguirá cuando la generación de units se ponga al día.
- En el canal docker, -storageNode de vminsert/vmselect también lo renderiza la plataforma en el momento del despliegue: el valor enlazado si existe un enlace storageNode, en caso contrario la dirección alcanzable del host par (<IP de gestión del host>:8400/8401), ya no el 127.0.0.1 inalcanzable dentro del contenedor.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Gestión de configuración (/config-management)</b></summary>


- Entrada independiente (grupo Ops): las configuraciones de todos los componentes desplegados se dan de alta automáticamente, con un inventario completo en la primera pantalla (host/componente/versión actual/estado de deriva/salud); las instancias existentes pueden darse de alta con un clic. Deriva «desconocida» significa nunca entregada o no dada de alta (sin versión activa con la que comparar). Los «destinos de enlace» en la fila son los archivos portadores en los que está montada la versión real (haz clic para gestionar; un portador puede contener varias versiones).
- Acciones en la fila: ver historial de versiones, entregar una versión elegida, activar la conciliación de deriva, adoptar y confirmar (cuando el estado del host difiere de la plataforma, mira primero la diferencia y luego decide adoptarla como versión de la plataforma o sobrescribirla mediante entrega). La conciliación de deriva solo compara los hashes de archivos del host contra la versión activa y marca, nunca sobrescribe. La adopción recupera el archivo actual del host como borrador de la plataforma que se convierte en versión activa al confirmarse (útil para la primera alineación tras el alta).
- Cinco comprobaciones se ejecutan automáticamente antes de la entrega: el hash de contenido coincide con el objeto validado, la versión activa no ha sido cambiada por otra persona, confirmar diferencias cuando la línea base no es la versión activa actual, doble confirmación de cambios de eliminación de módulo/clase de autenticación, y el método de aplicación del componente está verificado. Cualquier fallo bloquea con los motivos enumerados.
- Después de que el canal de despliegue termina, el estado de alta se escribe de vuelta automáticamente, sin registro manual.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Asistente de generación de configuración (/config) — tres motores, ocho pasos</b></summary>



Los tres motores de recopilación (SNMP, Telegraf, Categraf) comparten un asistente de ocho pasos con pasos y reglas idénticos; solo difiere la forma de la sección de escritura en el paso 6:

1. **Elegir motor y versiones de componentes**: elige el motor (snmp / telegraf / categraf) y luego el componente recopilador y la versión (desplegable de versiones = versiones bloqueadas en el registro). Con el motor snmp, vmagent se marca automáticamente y se bloquea como acompañante obligatorio (snmp_exporter solo traduce, vmagent hace el scrape) y no puede desmarcarse.
2. **Elegir dispositivos de destino**: selección múltiple de dispositivos dados de alta; los dispositivos a los que les faltan requisitos previos de generación aparecen atenuados con motivos (sin credenciales, sin instancia recopiladora propietaria, etc.) para que los dispositivos defectuosos nunca se cuelen en la generación.
3. **Elegir módulos MIB**: los módulos aplicables se enumeran a partir de la unión de las categorías de los dispositivos seleccionados (aplicabilidad = registro semántico × conjunto por defecto según tipo de dispositivo; lldp_neighbor es un especial de topología, de inclusión voluntaria; el módulo ups se aplica solo a device_type=ups; los módulos de nivel de activo quedan fuera del conjunto de sondeo, pero snmp.yml sigue conteniéndolos por completo).
4. **Seleccionar OID / columnas de tabla**: el catálogo MIB es una proyección del registro semántico; los módulos fuera de la tabla fallan cerrados. Las tablas se seleccionan por columna, e ifName siempre se incluye. La selección rápida de categorías OID está en la parte superior (tráfico de interfaz / errores y descartes / estado de interfaz / CPU / sensores de salud / sistema / activos / LLDP / UPS, alineadas con las familias semánticas); hacer clic en una categoría selecciona/deselecciona toda la familia, sincronizado en ambos sentidos con la selección por elemento.
5. **Verificación en vivo por elemento**: cada elemento seleccionado se recopila realmente (GET escalar, recorrido de columna de tabla con tope de 20 filas); solo pasan los elementos con valores, los elementos defectuosos se descartan por defecto (o se conservan explícitamente, marcados user_kept_after_failed_test); toda la prueba queda registrada en auditoría. Condiciones de generación: cada dispositivo×módulo tiene al menos 1 OID aprobado o conservado y un conjunto de selección guardado; las selecciones pendientes en otros módulos para un dispositivo elegido bloquean todo ese dispositivo; cuando las instancias recopiladoras propietarias difieren entre dispositivos, gana el primer dispositivo.
6. **Destino de escritura y enlace**: «en qué backend de monitorización escribir» se decide aquí, no mediante flags de despliegue: elige el destino de escritura de la lista de fuentes de datos (o un par desplegado mediante enlace con un clic), y la plataforma renderiza la sección de escritura en la salida: el motor snmp renderiza el remoteWrite y los destinos de scrape de vmagent, telegraf renderiza [[outputs.*]], categraf renderiza [[writers]]; sin selección usa el valor por defecto de la plantilla (loopback de un solo host). Tanto el destino de scrape como el de escritura son visibles y editables en la salida.
7. **Generar configuración**: por motor, se crea un borrador de config_versions (status=generated, nunca directamente activo): el motor snmp genera snmp.yml + la configuración de scrape de vmagent en pareja (la validación de cierre de referencias exige que la instancia exportadora de destino ya tenga el snmp.yml de ese módulo, así que snmp.yml primero); telegraf genera una configuración de recopilación con inputs.snmp; categraf genera la sección writers de la configuración principal más la configuración externa del plugin portador (conf/input.snmp/snmp.toml). Los borradores pueden seguir editándose y validándose en el asistente de despliegue.
8. **Entregar**: cinco comprobaciones previas a la entrega (hash de contenido, versión activa sin cambios por otros, confirmación de diferencias no basadas en la línea base, doble confirmación de cambios de eliminación/autenticación, verificación del método de aplicación) y luego la puerta de bloqueo de la matriz de aplicación. La configuración de scrape de vmagent no se sobrescribe por completo: solo se añaden/actualizan las secciones de job gestionadas por la plataforma (identificadas por job_name); todos los demás jobs existentes en el destino (incluidos los escritos a mano) se conservan, el archivo en sitio se respalda antes de la entrega (últimos 5, rotativo), y la entrega cuenta como aplicada solo tras validez YAML + recarga exitosa. Tras aplicar, decide el veredicto del plano de datos (cada instancia de destino activa + muestras de negocio llegando). Orden de entrega (motor snmp): primero la configuración de scrape de vmagent, espera a que se aplique y luego snmp.yml; la entrega inversa o simultánea queda bloqueada. Los módulos de ciclo lento (muestreo ≥300s) obtienen ventanas de veredicto según su propio ciclo, y la nota del veredicto dice «ciclo lento en curso»: es una regla de espera, no un fallo.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Vista general de la plataforma (/overview)</b></summary>



- Una pantalla: contadores en vivo y listas de anomalías de hosts/instancias/órdenes/deriva de configuración/copias de seguridad, desde GET /api/overview (agregación real; vacío cuando no hay datos, nunca fabricado).
- La tarjeta «deriva de configuración» salta a la página de gestión de configuración para ver detalles.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Centro de despliegue (/deploy-center)</b></summary>


- El centro de despliegue solo hace «progreso + registros»: la lista de órdenes muestra número de orden, tipo, destino (host · componente), una barra de progreso en vivo (pasos x/y, actualización automática mientras está en curso, mismo componente que la página de clústeres), estado y horas de inicio/fin; las acciones de fila son solo detalles de pasos, reintentar paso fallido y reversión de toda la orden. Las órdenes no se crean aquí: actualización/cambio de configuración/desconexión van mediante acciones a nivel de instancia en el registro de hosts, las instalaciones mediante el asistente de despliegue, y las salidas de configuración más la conciliación de deriva se ven/inician por host en la página de detalle del host.
- Entregar una versión cuya matriz de aplicación no está verificada (pending_verify) devuelve 422.
- Reversión de toda la orden («Revertir toda la orden» en la fila de la orden): primero vista previa, por host y componente, la versión/configuración a la que volverá y los motivos para no revertir (sin versión anterior, cambios posteriores, etc.); al confirmarse se crea y ejecuta una orden de reversión (POST /api/deploy-orders/:id/rollback). Una orden de reversión no se autorrevierte.
- Actualización con configuración: al crear una orden de «actualización» de instancia en el registro de hosts puedes llevar opciones de configuración: la vista previa de actualización enumera elemento por elemento las diferencias entre la plantilla nueva y la antigua; marca qué diferencias trasladar, las no marcadas conservan los valores antiguos. Dos modos de comparación: tres vías cuando el renderizado original de plantilla de la configuración actual puede rastrearse (separa ediciones manuales de cambios de plantilla); dos vías en caso contrario (enumera cada diferencia entre la configuración actual y la nueva plantilla, por defecto conservando el contenido actual). Al confirmarse se crea la orden de actualización: la nueva configuración se escribe tras el intercambio del binario y antes de arrancar la nueva versión, y se activa solo tras superar los tres pasos de veredicto; cualquier fallo de paso primero reescribe la configuración antigua y luego restaura el binario antiguo; si la restauración falla, se crea automáticamente una orden de reversión de toda la orden.
- Puerta de copia previa a la acción: las órdenes de instalación, reversión de toda la orden, ciclo de vida y cambio de configuración toman una copia de la plataforma (tipo «pre-action») antes de crear la orden de ejecución; un fallo de copia rechaza la orden directamente (503 pre_action_backup_failed): nunca ejecutar en estado defectuoso. dry_run no lo activa.
- Mutex en curso de la misma instancia: si el mismo componente en el mismo host ya tiene una orden de instalación/actualización/desinstalación en curso (aún no terminal), crear una nueva orden para el mismo hueco se rechaza (409 order_inflight_conflict, nombrando la orden en curso): los componentes dependientes también están dentro de la superficie del mutex (p. ej. mientras una orden de promtail está en curso, su dependencia loki no puede retirarse primero). Crea la orden después de que la que está en curso termine; reenviar el mismo plan sigue pasando por repetición idempotente y no es un conflicto; las órdenes dry_run no participan.
- Respaldo de plantilla para primeras instalaciones sin configuración: cuando una orden de instalación no lleva versión de configuración, los componentes con plantilla de asistente obtienen una configuración por defecto renderizada por la plataforma escrita y entregada (para que los contenedores no entren en bucle de caída por un archivo de configuración ausente). Si el archivo ya existe en el host: idéntico byte a byte a la plantilla actual → aceptado como presente; un renderizado antiguo de plantilla de la plataforma no activado bajo gestión de versiones de configuración → se actualiza automáticamente a la plantilla actual (recibo de paso marcado template_refreshed); las configuraciones aportadas por el operador y los archivos bajo una versión activa nunca se sobrescriben.
- Desinstalación/desconexión (retiro): el retiro de instancia pasa por una orden de ciclo de vida; tras el retiro, el alta de configuración sale en sincronía (marcada retirada en la lista de gestión de configuración, ya no en conciliación de deriva).
- Informe de despliegue: tras completarse cada orden, su informe de despliegue (componente/host/versión/resumen de resultado) puede exportarse desde el centro de despliegue.
- Las rutas de artefactos para órdenes de ciclo de vida son obligatorias en el momento de ejecución; sha256 se calcula al crear la orden y se concilia contra el digest bloqueado en el registro de versiones.
- Zona de reciclaje (destinos de reversión): la reversión de todo el grupo se ejecuta por grupo en la página de despliegue de clústeres (con contexto de veredicto de todo el grupo); desinstalación/retiro pasa por «Desconectar» en la fila de instancia en el registro de hosts (opcionalmente borrando también los datos); la reversión de versión de configuración se ejecuta por versión en la página de gestión de configuración.
- La vista previa del plan y la orden de instalación ocurren en el asistente de despliegue; la vista previa del plan no se persiste, y esta página no tiene lista de planes históricos.
- Acciones a nivel de instancia (filas expandidas en el registro de hosts y la tabla de instancias del detalle del host): cada fila tiene «Actualizar», «Cambio de configuración» y «Desconectar»: actualizar elige una versión de destino del registro (deshabilitado con nota «ya es la última» cuando no existe versión superior); cambio de configuración elige el destino de configuración y la versión de esa instancia para entregar; desconectar es una orden de desinstalación (opcionalmente borrando datos). Las tres crean órdenes mediante el motor de órdenes y luego saltan al centro de despliegue para ver el progreso.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Despliegue de clústeres (/cluster-deploy)</b></summary>



- Asistente por pasos para construir un clúster (tres pasos, cada uno revisitable, estado conservado): paso 1 elegir hosts (sin host marcado = no se puede continuar); paso 2 asignar roles (composición por filas de rol: vmstorage/vminsert/vmselect/vmauth, marca roles por host; vmauth es obligatorio y está marcado por defecto en el primer host; conflictos de puerto señalados al momento); paso 3 establecer parámetros y confirmar la orden (nombre del grupo, una versión bloqueada para todo el clúster, modo de despliegue/ejecución, cuenta/contraseña de vmauth, confirmación de escala; número de fragmentos = número de hosts de almacenamiento, factor de replicación derivado automáticamente: 2 cuando los hosts de almacenamiento ≥2, 1 para un solo host). No hay paso de plantilla/perfil: lo que ves es lo que se ordena; tras ordenar, las órdenes por nodo se ejecutan como un lote.
- vmauth es obligatorio: aterriza con el clúster en el despliegue de todo el clúster; también puede desplegarse de forma independiente como instancia normal para que vmagent/vmalert lo elijan como entrada remoteWrite. Tras el despliegue de todo el clúster, vmauth se registra automáticamente como fuente de datos, y el veredicto del clúster se vuelve verde solo tras superar escrituras reales y consultas reales a través de él.
- Todo el clúster, una orden: entrega de grupo = subórdenes por nodo ejecutadas como un lote; si algún nodo del grupo falla, todo el grupo no se entrega. La reversión es una acción «Revertir todo el grupo» en la lista de grupos (miembros retirados uno a uno, datos conservados). Tras el despliegue la plataforma ejecuta automáticamente un veredicto de todo el clúster (fila de grupo marcada «auto»); también puede volver a ejecutarse manualmente.
- Veredicto del clúster = quórum en línea + cobertura completa de fragmentos + factor de replicación cumplido; si el estado de algún nodo es desconocido, todo el grupo no se juzga sano (lo desconocido nunca es verde). Detener un nodo de almacenamiento vuelve el veredicto no verde y nombra los fragmentos no cubiertos; vuelve a verde tras la recuperación.
- Ampliación: los datos antiguos no se rebalancean automáticamente tras añadir nodos de almacenamiento; la ampliación necesita una ventana manual. Antes de la entrega hay un paso de «confirmación de anotación de ampliación»; sin confirmación la API bloquea con 422.
- Aislamiento por grupo: cada grupo tiene una base de aislamiento (primer grupo 0, luego incrementando); los puertos se desplazan por base (+100/grupo), los nombres de contenedor/directorio/unit llevan un sufijo de grupo, de modo que varios clústeres pueden coexistir en un host; los grupos existentes conservan base 0, sin cambios.
- Requisito previo: los componentes de clúster en el registro (vmstorage/vminsert/vmselect/vmauth) deben estar primero totalmente registrados en el registro de componentes (seed); la página bloquea con un aviso si falta alguno.
- Reglas de parámetros: el factor de replicación (-replicationFactor) se establece en el lado de vminsert, ≤ número de fragmentos; número de fragmentos = número de nodos con rol de almacenamiento, calculado automáticamente; coubicación = varios roles en un host.
- Reglas de campos de formulario: versión del clúster = los cuatro componentes bloqueados a una versión, elegida una vez; canal de despliegue = un canal para todo el grupo (docker o systemd); modo de ejecución execute = entrega real, dry_run = comprobación previa real + solo lectura (nada aterriza en los hosts).
- Actualización rodante de todo el clúster: «Actualizar todo el grupo…» en la fila del grupo, elige una versión de destino y todo el clúster rueda nodo a nodo bloqueado a una versión (el nodo que contiene la entrada vmauth rueda el último; dentro de un nodo storage→insert→select→auth). Cada nodo debe superar el sondeo antes de avanzar; cualquier fallo de nodo detiene la rodada y muestra el estado de versiones mixtas tal cual. Tras una rodada detenida o completada, «Degradar a la versión previa a la actualización» revierte todo el clúster en orden inverso desde la instantánea previa a la rodada. Una ronda de veredicto se ejecuta automáticamente tras completarse la actualización.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Despliegue en grupo de Nightingale (clave de componente: nightingale)</b></summary>


- Nightingale no usa instalación simple: los grupos deben crearse mediante el endpoint de grupo (una orden de instalación simple se bloquea con un aviso para usar la creación de grupo): MySQL + Redis + el propio Nightingale, tres servicios en una orden, viviendo y muriendo juntos, reversión de todo el grupo.
- Parámetros del grupo: host de destino, versión, modo de ejecución (dry_run/execute), contraseña de administrador (obligatoria, ≥8 caracteres, contraseña por defecto oficial prohibida: el administrador se crea con esta contraseña en el primer arranque con semántica de cambio forzado), contraseña de MySQL (opcional; generada por la plataforma y guardada como perfil de credencial), fuente de datos VM (elegida explícitamente de la lista de fuentes de datos, usada para registrar la fuente de datos de métricas de Nightingale dentro del grupo).
- Las tablas se crean automáticamente en el primer arranque; tras el despliegue la fuente de datos VM se registra automáticamente en Nightingale (seleccionable allí directamente para gráficos y alertas). El nombre de grupo por defecto es host-<número de host>; crear otro grupo en el mismo host colisiona en el nombre: cambia el nombre del grupo y reintenta.
- El retiro pasa por la reversión de todo el grupo: los tres servicios se retiran uno a uno y se verifica que están detenidos y vacíos antes de que aterrice la marca «revertido».

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Hosts y detalle de host (/hosts)</b></summary>


- El alta de hosts, la instalación de Docker y el estado viven aquí; las listas de comandos de instalación de Docker van a los registros de tareas y auditoría.
- El estado de instancia se renderiza tal como se sintetiza a partir de cuatro fuentes; la auditoría puede filtrarse por tipo de objeto host.
- La página de hosts guarda solo referencias de credenciales; los perfiles de credenciales se gestionan en la página «Credenciales».
- La instalación de Docker es una tarea de minutos: tras devolverse el número de tarea, observa el progreso y la cola del registro en el centro de tareas; profundiza en pasos y recibos mediante el centro de tareas por número de orden de despliegue.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Dispositivos (/devices)</b></summary>


- Importación CSV: las filas con error se muestran una a una, nunca un fallo silencioso de todo el lote.
- El intervalo de recopilación a nivel de dispositivo es un valor por defecto; los intervalos reales caen en niveles de tráfico/estado/salud/vecino en las capas de conjunto de selección y módulo.
- Límite: las acciones por lotes de dispositivos POST /api/devices/batch no tienen panel en esta página.
- La presentación actual es la lista mínima de dispositivos; paginación/filtrado/exportación CSV no están en esta página.
- Habilitación SNMP con un clic mediante SSH (acción de fila «Habilitar mediante SSH»): primero crea una credencial SSH en la página de credenciales (clave privada device_config_ssh / ssh_password), elige la credencial en el cajón y vincula el dispositivo → «Detectar marca y estado SNMP» (sondeo de solo lectura que identifica automáticamente la marca; huella del host registrada en la primera vista, comparada estrictamente después) → rellena la comunidad v2c o el usuario/autenticación/cifrado v3 más nombre/ubicación/contacto del sistema → «Previsualizar comandos completos» y revísalos uno a uno (cambiar parámetros requiere volver a previsualizar) → «Habilitar con un clic» (código de confirmación de alto riesgo) → eco por comando, detenerse ante error sin reintentar, finalmente un GET SNMP real de sysDescr con los nuevos parámetros: solo un aprobado cuenta como habilitado. Diez marcas: Linux genérico (net-snmp, instala automáticamente el paquete si falta, verificado en hardware real), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (comandos verificados línea a línea contra referencias oficiales de comandos del fabricante; las marcas sin verificación en hardware real están marcadas «pendiente de calibración en producción» en la interfaz: revisa los comandos completos en un dispositivo de prueba antes del uso en producción). La auditoría registra solo ID de credenciales y hashes de comandos, nunca contraseñas.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Registro de componentes y versiones (paso 2 del asistente de despliegue «Registro de versiones»)</b></summary>


- La biblioteca de componentes ha salido de la navegación de nivel superior: el registro de componentes/versiones/artefactos y la gestión de versiones viven en el cajón «Registro de versiones» junto al paso 2 «Elegir versiones» del asistente de despliegue; la antigua dirección /components redirige al asistente y abre ese cajón. La vista de registro solo presenta registro y versiones; no despliega directamente.
- Política de canales de Alertmanager: actualmente solo correo electrónico / Webhook (tope de fase 1, otros canales no integrados); el título del cajón de componentes indica solo su propósito, la política de planificación se registra solo aquí.
- La gestión de versiones sigue VS-1: cambiar la versión por defecto = exactamente un cambio + auditoría. La cobertura del canal Docker y los digest oficiales de imagen están en el libro interno.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (clave de componente: prometheus)</b></summary>


- Un componente de extensión de la plataforma, distinto de la configuración de scrape de vmagent: su propio archivo de configuración es prometheus-server.yml (la configuración de scrape de vmagent es prometheus.yml, sin colisión de nombres); versión por defecto v3.16.0, desplegable mediante docker y systemd.
- Uso: en el asistente de despliegue, marca prometheus como cualquier componente → elige versión → elige hosts → elige canal → edita su configuración en el paso 5 (global/scrape_configs/remote_write/rule_files y otras secciones de nivel superior) → guarda el borrador y valida (tiene validación de configuración dedicada: los campos de nivel superior o formas de sección erróneos se nombran con números de línea) → crea la orden y entrega.
- Endpoint de salud /-/healthy (9090); tras el despliegue se registra automáticamente como fuente de datos (tipo Prometheus) y puede ser elegido por el enlace de grafana como fuente de datos de métricas; vmagent puede escribir remotamente en él, tras lo cual el sondeo en la página de fuentes de datos debería mostrar activo.
- Nota: los cambios de configuración pasan por órdenes de cambio de configuración (copia automática antes de ordenar; un fallo de copia rechaza la orden); los archivos de reglas referenciados por rule_files deben existir en la ruta aterrizada en el host de destino: eso corre por tu cuenta.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (clave de componente: categraf)</b></summary>


- Un componente formal: seleccionable en el asistente de despliegue, canales docker / systemd en la misma cadena que otros componentes; intervalo de recopilación por defecto 60 segundos.
- El paso de configuración del asistente escribe la configuración principal config.toml (plantilla de la plataforma): [global] toma el nombre de host elegido, providers=["local"]; [[writers]] por defecto el primer host :8428: cámbialo al destino de escritura real; la sección [http] habilita la escucha en :20090, endpoint de salud /metrics (la regla de salud se registra como por verificar hasta que el sondeo en vivo la rellene; la plataforma no finge que está verificada).
- Las secciones ibex y heartbeat de Nightingale necesitan la dirección del servidor n9e, que la plataforma no codifica de forma fija: ambas secciones están desactivadas y la dirección vacía en la plantilla; rellénalas cuando haga falta.
- La configuración del plugin SNMP sigue produciéndose por dispositivo en la página «Generación de configuración» (conf/input.snmp/snmp.toml), una línea separada del despliegue del propio componente: en systemd la configuración del plugin aterriza en el mismo directorio que la configuración principal y se carga mediante el proveedor local; en docker hoy solo se monta el archivo de configuración principal, y la configuración del plugin debe colocarse en /etc/categraf/input.snmp/ del contenedor por separado (brecha conocida).
- Las filas de versión (v0.5.24/v0.5.23/v0.5.22/v0.5.19) estaban todas pendientes de verificación al registrarse; las órdenes se abren solo tras que digestfill rellene los digest de imagen/activo.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Paquete de paneles de componentes de la plataforma de Grafana (entregado automáticamente al desplegar grafana)</b></summary>


- Cuando grafana se despliega con una fuente de datos de métricas enlazada, la plataforma genera el paquete de paneles «Componentes de la plataforma» junto al aprovisionamiento de la fuente de datos, aterrizando en la carpeta de Grafana «Componentes de la plataforma» (entrega por proveedor de archivos). Los paneles de dispositivos usan el canal de paneles de dispositivos de la página MIB; los dos nunca se mezclan.
- Qué paneles se incluyen depende de dos cosas: la forma del backend detrás de la fuente de datos de métricas (VictoriaMetrics de un solo nodo / clúster VM / Prometheus) más los componentes que se ejecutan en el mismo host o en la misma orden que grafana (vmagent/vmalert/prometheus): componentes ausentes significan paneles ausentes.
- Los paneles referencian la fuente de datos mediante la variable de dashboard DS_METRICS, nunca un uid o dirección codificados de forma fija; los uid llevan el prefijo fijo mibui-plat-, y volver a desplegar sobrescribe el mismo uid. Los archivos antiguos en el directorio de paneles se borran antes de la entrega, de modo que los cambios de composición (componente desconectado, cambio de forma del backend) no dejan paneles obsoletos.
- Grafana sin fuente de datos de métricas enlazada: todo el paquete se omite, el motivo se escribe en el detalle de la orden de despliegue y la orden no se bloquea. Para que los paneles dibujen curvas, el /metrics propio de estos componentes ya debe estar siendo scrapeado en la fuente de datos elegida.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Credenciales (/credentials)</b></summary>


- Perfiles con nombre; texto plano al entrar, cifrado en reposo, enmascarado al salir; cambia un perfil una vez y cada referencia lo sigue.
- Rotación (fila de perfil «Rotar»): rotación con estado en tres pasos: primero prueba la conectividad con la nueva contraseña contra dispositivos/instancias que referencian el perfil; solo cambia las referencias tras superar la prueba, conservando la contraseña antigua para reversión con un clic durante 24h; si la prueba falla, nada cambia y se nombran los objetos fallidos. Toda la rotación se audita. Las ediciones simples (sin rotación) surten efecto inmediatamente sin probar: usa rotación para credenciales importantes.
- Las credenciales SNMP son de solo lectura en toda la plataforma; las contraseñas v3 son cargas de ranura secreta (#auth/#priv registran solo ranuras de clave).
- Las comunidades de escritura / permisos de escritura no pueden perfilarse; una cadena de comunidad es material de solo lectura y nunca se devuelve tras perfilarse.
- Al editar un perfil, dejar secreto/contraseña vacío conserva el valor actual; las claves privadas SSH toman texto PEM OpenSSH completo; las contraseñas SSH son una solución provisional: prefiere claves privadas; las credenciales api_token no admiten rotación con estado, edita el perfil directamente.
- Inspección de credenciales = un único GET sysUpTime.0 a cada dispositivo que referencia el perfil; los cambios de clasificación se auditan.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>Biblioteca MIB y árbol OID (/mib-library, /mib-oid)</b></summary>


- Los paquetes MIB deben superar tres validaciones: sintaxis, completitud de IMPORTS, definiciones de objetos; los paquetes fallidos nunca entran en el árbol OID. El árbol OID proyecta solo paquetes verificados y semillas preestablecidas; la procedencia de selección es vendor_mib | rfc | measured.
- Importación a la biblioteca MIB: archivos sueltos mediante POST /api/mib-packages, paquetes zip mediante POST /api/mib-packages/import; marcas verificadas por rango de número de empresa (Huawei 2011 / H3C 25506 / Cisco 9).
- La lista negra protege contra tablas enormes / recorridos de todo el árbol (las raíces de subárbol en mib-2 y por debajo siempre están bloqueadas); las pruebas en vivo de un solo punto usan las credenciales del perfil del dispositivo (sin rellenar a mano), y las clasificaciones de fallo por OID erróneos/aciertos de lista negra se registran tal cual.
- Subir un paquete MIB = volver a subir una nueva versión al actualizar; las versiones antiguas se conservan. El árbol OID se construye a partir de resultados de compilación, distinguiendo escalares/tablas con INDEX mostrado segmento a segmento; el sufijo de instancia escalar .0 siempre está presente.
- Con una biblioteca MIB vacía, importa archivos arriba (.mib/.my/.txt o .zip), o registra un directorio mediante «Escanear fuente»: el escaneo previsualiza primero y solo ingiere tras confirmación; haz clic en una tarjeta de paquete de versión para detalles a nivel de archivo y brechas.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Activos de plantilla (retirado)</b></summary>

- La página solo registraba, nunca renderizaba, con cero referencias al sistema de plantillas de generación de configuración/asistente; la entrada de la barra lateral y la página se eliminan. Las tablas de registro y API del backend permanecen tal cual (0 filas); restaurarlo necesita un proyecto nuevo.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Calidad de recopilación (/quality)</b></summary>


- Conectado a GET /api/quality/silent-devices y POST /api/health/synthesis/run; el silencio se juzga como síntesis de cuatro fuentes «fuente 4 frescura de datos» = caído.
- Regla: consumir la última ronda de síntesis de cuatro fuentes, sin juicio separado; una lista vacía ≠ sin silencio: sin registro de síntesis, available=false y primero debe ejecutarse una ronda de síntesis de salud.
- Instancia de componente silenciosa = desplegada con plano de datos fuente 3 caído (up=0 continuamente más allá de los ciclos umbral); las pistas de serie ausente reutilizan el selector ya evidenciado durante la síntesis (Detail.selector + samples=0), sin segundo juicio de consulta.
- Límites: caso especial de caída de recuento de muestras >30%, caso especial de retroceso de sysUpTime con clasificación estructurada de fallos y programación periódica en segundo plano aún no están conectados.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Registros (/logs)</b></summary>


- Conectado a L1 POST /api/logs/search (plataforma / despliegue / tarea, ventana de tiempo ≤90 días, nivel, AND multitérmino, page_size ≤500, cursor keyset); barandillas de escaneo platform≤20000 / deploy≤2000 / task≤20000.
- Límite (WP-08): fragmentación mensual de syslog de dispositivos y FTS5 aún no están conectados; los filtros device_id / group_id / severity_max / facility / program no se admiten por ahora.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Centro de eventos (/events)</b></summary>


- Filtrado y paginación de solo lectura; la API de marcar como leído está fuera del contrato actual. Los campos de filtro coinciden con parámetros API: kind (tipo de evento, p. ej. deploy_failed), severity (info/warn/error), read, from/to (ventana de tiempo).
- El lado de lectura lee solo platform_events (despliegue/copia de seguridad/salud y otros eventos de plataforma), estrictamente separado de informes de relleno de Agent (agent_events), flujos de tareas (task_events) y Traps SNMP. Cableado de productores: motor de despliegue (una fila por fallo real de orden), copia de seguridad (una fila para éxito/fallo), síntesis de salud (una fila por ronda completada).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Auditoría (/audit)</b></summary>


- Los registros de auditoría son de solo adición: la API de consulta no tiene entrada de actualización/eliminación, y esta página no tiene entrada de edición.
- Alcance registrado: creación de órdenes y transiciones de estado, entrega y adopción de configuración, perfilado/rotación/inspección de credenciales, retiro de instancias y reversión de todo el grupo, confirmaciones de operaciones de alto riesgo, armado de copia de seguridad y restauración, inicio de sesión y cambios de cuenta: todas las operaciones de escritura totalmente auditadas (quién, cuándo, sobre qué objeto, qué se hizo, resultado).
- Uso: filtra por tipo de objeto (p. ej. host / deploy_order / credential) y acción, pagina hacia atrás en el tiempo; exporta el resultado del filtro actual para conservación o entrega de auditoría. La auditoría es una superficie de evidencia de solo lectura: ninguna operación de negocio en la página reescribe filas de auditoría existentes.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Centro de tareas y detalle de tarea (/tasks)</b></summary>


- Las tareas las encola el motor de ejecución; al reiniciar el ejecutor, la conciliación de arranque juzga las tareas sobrantes a estados terminales; fuente de eventos task_events (seq monótono), la reconexión rellena por last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Primer arranque (/setup)</b></summary>


- Dos pasos: establecer la clave maestra de la plataforma → crear la cuenta de administrador. Otras funciones no están disponibles hasta completar ambos; después esta entrada del asistente se cierra permanentemente y aterrizas en la vista general.
- El texto plano de la clave maestra se muestra solo una vez: expórtalo y guárdalo inmediatamente, guardado por separado de las copias de seguridad; perderlo hace las credenciales irrecuperables.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Ajustes (/settings)</b></summary>


- Operaciones de escritura conectadas: crear copia POST /api/backups, armado de restauración POST /api/backups/:id/restore (detener e intercambiar archivos), crear/editar/deshabilitar cuenta POST/PUT/DELETE /api/users.
- Código de confirmación de operaciones de alto riesgo (la tarjeta «Código de confirmación de operaciones de alto riesgo» en la página de ajustes): en modo sin inicio de sesión, operaciones de alto riesgo como retiro, reversión de todo el grupo, reversión de configuración y restauración de copia requieren un código de confirmación secundario (protección contra llamadas erróneas por script). El código lo configura en el servidor quien despliega (MIBUI_DANGER_CONFIRM_CODE); introducirlo en la página de ajustes lo conserva solo en esta sesión de página (se borra al cerrar), y se adjunta automáticamente al ejecutar operaciones de alto riesgo.
- Regla de restauración de copia: restauración = detener e intercambiar archivos. La API verifica sha256, toma automáticamente una copia previa a la restauración, genera el script de restauración y establece el estado de restauración pendiente; el intercambio de archivos y el reinicio los hace el script mientras está detenido. El archivo de clave maestra no se empaqueta en las copias (el descifrado de credenciales tras la restauración depende de la clave maestra original, que debe conservarse por separado de las copias).
- Copias programadas (tarjeta «Copia programada y directorio de copias» de la página de ajustes): instantáneas de la base de datos de la plataforma a intervalos, conservando solo las últimas N; con «copia automática antes de acciones importantes» activado, se toma una copia automáticamente antes de ordenar despliegue / reversión de toda la orden / ejecución de desinstalación; restauración con un clic = tras armar, la plataforma intercambia automáticamente la base de datos en el siguiente arranque (copia previa automática primero), y el armado puede revocarse (DELETE /api/backup-restore/pending). Tres reglas de copia: las copias programadas y previas a la acción conservan solo las últimas N, las más antiguas se borran automáticamente; las copias manuales y previas a la restauración nunca se borran automáticamente. Los propios ajustes de copia viven en la base de datos de la plataforma, de modo que restaurar una copia antigua también restaura los ajustes de ese momento.
- Límites: guardado de ajustes globales SPEC B15 (umbrales/concurrencia/retención/health_policies) y exportación/rotación independiente de clave maestra aún no están conectados.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Copia de seguridad y restauración (página de ajustes)</b></summary>


- Tres tipos de copia: **copias programadas** (tarjeta «Copia programada y directorio de copias» de la página de ajustes, instantáneas de la base de datos de la plataforma a intervalos), **copias previas a la acción** (tomadas automáticamente antes de acciones importantes como ordenar instalación / reversión de toda la orden / desinstalación / cambio de configuración; un fallo de copia rechaza la orden, véase Centro de despliegue), **copias manuales** («Crear copia» en la lista de copias). Más la **copia previa a la restauración**: tomada automáticamente cuando se ejecuta el armado de restauración.
- Retención: las copias programadas y previas a la acción conservan cada una solo las últimas N (cambiable en la tarjeta de ajustes; valor actual de la plataforma 1), las más antiguas se borran automáticamente; las copias manuales y previas a la restauración nunca se borran automáticamente: bórralas manualmente en la lista de copias.
- Restauración = armar el intercambio de base de datos: hacer clic en «Restaurar» en una fila de copia la arma: la API verifica el sha256 de la copia, toma automáticamente una copia previa a la restauración, genera el script de restauración y establece el estado «restauración pendiente»; el intercambio real de archivos ocurre en el siguiente arranque de la plataforma mientras está detenida (detener e intercambiar), tras lo cual la plataforma está en el estado del momento de la copia. El armado puede revocarse (DELETE /api/backup-restore/pending); tras la revocación el siguiente arranque entra en la base de datos existente como siempre. Toda la restauración se audita y se registra como eventos de plataforma.
- La clave maestra no se empaqueta en las copias: las copias contienen solo la base de datos de la plataforma; el descifrado de credenciales tras la restauración depende del archivo de clave maestra original, que debe conservarse por separado de las copias (véase «Primer arranque»). Los ajustes de copia viven en la base de datos de la plataforma, de modo que restaurar una copia antigua también restaura los ajustes de copia de ese momento.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Herramienta de relleno de digest de versiones (comando de operaciones)</b></summary>


- Las filas digest_pending en versiones de componentes pueden rellenarse sin conexión con la herramienta: backend/cmd/digestfill calcula sha256 a partir de fuentes oficiales y lo registra (solo se escriben digest reales calculados por la herramienta; si no puede calcularlo, la fila permanece pendiente, nunca fabricada).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Fuentes de datos (página «Fuentes de datos» del grupo Ops)</b></summary>


- Las fuentes de datos son entidades de primera clase: nombre, tipo (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), dirección de consulta, dirección de escritura, autenticación, notas. Dos orígenes:
  - **Registro externo**: «Añadir fuente de datos» en la página de fuentes de datos registra una fuente de datos externa existente; para tipos de métricas, una dirección de escritura vacía se deriva de la dirección de consulta + /api/v1/write. Se sondea una vez inmediatamente tras el registro.
  - **Desplegado por la plataforma**: vmauth, VictoriaMetrics de un solo nodo, vmselect, vminsert, Prometheus, VictoriaLogs y Loki desplegados por la plataforma se registran automáticamente tras el despliegue (origen marcado «desplegado por la plataforma»), con direcciones que siguen los endpoints de instancia; tales filas solo pueden tener notas editadas y no pueden borrarse aquí (se eliminan automáticamente con la desinstalación de la instancia).
- El estado se deriva solo del sondeo: disponible (consulta en tiempo real/endpoint de salud sondeado con éxito), sin confirmar (aún no sondeado, o el endpoint requiere autenticación: el sondeo no lleva credenciales, el estado permanece gris), inalcanzable (sondeo fallido, motivo anotado). La plataforma sincroniza + sondea cada 2 minutos; la página ofrece «Sincronizar y sondear» manual o «Sondear» por fila.
- Uso: el destino de escritura de vmagent, la fuente de datos de vmalert y las fuentes de datos de métricas/registros de grafana se seleccionan todas de esta única lista (el «enlazar fuente de datos» en el paso de configuración del asistente de despliegue). Si no existe una fuente de datos adecuada en el selector, haz clic en «Añadir fuente de datos» para registrar una externa existente al momento; se selecciona automáticamente y guarda el enlace, sin necesidad de salir del asistente.
- vmagent ya no obtiene victoria-metrics completado a la fuerza: desplegar vmagent instala solo él mismo; el destino de escritura se elige de las fuentes de datos en el paso de configuración, o se aplica el valor por defecto de la plantilla (loopback de un solo host), y los enlaces pueden añadirse después en gestión de configuración seguido de volver a desplegar.
- Límites: una fuente de datos ocupada por enlaces de componentes no puede borrarse (desenlaza primero); remoteWrite/remoteRead de vmalert no siguen enlaces de fuente de datos (en forma de clúster, la escritura de vuelta de estado usa el plano de escritura, un par distinto del plano de consulta); los enlaces de fuente de datos de grafana surten efecto mediante archivos de aprovisionamiento escritos en el momento de desplegar grafana: tras cambiar enlaces, vuelve a desplegar grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Constructor de paneles (página «Constructor de paneles» del grupo Ops)</b></summary>



- Uso: nombra la construcción → elige una fuente de datos de métricas registrada → selecciona datos → «Generar paneles» → «Vista previa» para ver gráficos → «Guardar construcción» → en «Entregar a Grafana», elige la instancia grafana de destino y la credencial, lee y selecciona su fuente de datos → «Entregar». Las construcciones pueden volver a editarse y entregarse, sobrescribiendo el mismo dashboard por el mismo uid sin duplicados.
- Dos formas de seleccionar datos: ① métricas de componentes: la lista de métricas se consulta en vivo desde la fuente de datos elegida agrupada por job (los nombres de job de scrape de la plataforma son nombres de componentes); solo marca nombres de métricas. ② métricas de dispositivos SNMP: elige un dispositivo y luego marca OID de la tabla de asignación de paneles MIB (la misma tabla y construcción que el generador de paneles de dispositivos panelgen).
- PromQL lo monta la plataforma: métricas simples como `metric{job="component"}`; contadores (`*_total`/`*_count`) envueltos automáticamente en `rate(...[4m])` (ventana derivada del intervalo de scrape de 60 segundos); paneles SNMP montados por forma de tabla de asignación (clase rate rate×8, clase estado valores brutos con nombres de enumeración traducidos). Cada panel en la lista muestra su PromQL final.
- Vista previa: la plataforma ejecuta query_range directamente contra la fuente de datos; los paneles sin datos o con una fuente de datos no sondeable indican el motivo por panel, sin gráficos vacíos. Antes de la entrega, la plataforma ejecuta de nuevo una consulta instantánea por panel; cualquier panel sin datos bloquea toda la orden por nombre: los gráficos vacíos nunca se envían.
- Límites: la vista previa y las comprobaciones de datos previas a la entrega no llevan credenciales de fuente de datos (misma regla que el sondeo): si el endpoint de la fuente de datos requiere autenticación, los errores se informan tal cual; la entrega pasa por la API de Grafana de destino con una credencial elegida de la bóveda de credenciales (clave API o «usuario:contraseña»). Los paneles SNMP requieren que los datos del dispositivo ya estén en la fuente de datos elegida (vmagent scrapeando snmp-exporter y escribiéndolos); en caso contrario la vista previa muestra sin datos y la entrega se bloquea: comportamiento esperado, no un fallo. El paquete de paneles de dispositivos (entrega de paneles de dispositivos en la página MIB) es un canal existente separado que coexiste con el constructor.
- Regla de título: los títulos de paneles de Grafana llevan solo el nombre semántico (el nombre de significado de negocio de la métrica), nunca nombres de dispositivo/objeto: los nombres de objeto van en leyendas y descripciones de panel; la única excepción son los paneles de un solo objeto, titulados «nombre semántico · nombre de objeto» (nombre semántico primero). Los títulos y descripciones de dashboard llevan la lista de objetos seleccionados. La vista previa dentro de la plataforma es de dos líneas (nombre de objeto gris pequeño + nombre semántico brillante), lo que no entra en conflicto con la regla del lado de Grafana.
- Presentación multidispositivo: la misma métrica en varios dispositivos se fusiona en un gráfico (la leyenda distingue dispositivos), nunca un gráfico por dispositivo; con muchos dispositivos el gráfico dibuja solo curvas TopN, el resto se enumera en la descripción del panel, y la profundización en un solo dispositivo usa el canal de paneles de dispositivos.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Cuatro colores de estado</b></summary>


- OK (verde) / advertencia (amarillo) / anormal (rojo) / desconocido (gris); la leyenda no está en mosaico en ninguna página: pasa el cursor sobre cualquier insignia de estado para ver la referencia de cuatro colores. Lo desconocido siempre es gris; la plataforma nunca pinta lo desconocido de verde.

</details>

</details>
