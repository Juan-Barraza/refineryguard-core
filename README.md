# RefineryGuard Core

API Go para inventario, análisis y aprobaciones. El navegador usa Core a través de Nginx. El worker procesa los análisis en segundo plano y Analytics recibe los datos autorizados por Core.

**Accesos locales** · [Swagger UI](http://localhost:8088/docs/) · [OpenAPI YAML](http://localhost:8088/openapi.yaml) · [Salud](http://localhost:8088/healthz) · [Disponibilidad](http://localhost:8088/readyz) · [Colección Postman](docs/postman/core-api.postman_collection.json)

[Arranque](#1-arranque-local) · [Usuarios y Excel](#2-usuarios-y-excel) · [Roles](#3-roles-y-permisos) · [Frontend](#4-conectar-frontend) · [Rutas](#5-endpoints) · [Postman](#6-flujo-en-postman) · [Reservas](#7-planes-y-reservas) · [Políticas](#8-aplicar-una-política) · [Pruebas](#10-pruebas-y-diagnóstico)

[Indicadores de Analytics](docs/ANALYSIS_INDICATORS.md) · [Infraestructura AWS y Vercel](infra/terraform/README.md)

## 1. Arranque local

Necesitas Docker con Compose v2 compatible con `env_file.required`, Go 1.26 para las herramientas locales y PowerShell 7 (`pwsh`, también en macOS/Linux) para los scripts. Ejecuta los comandos desde la carpeta que contiene `compose.yaml`. La estructura esperada es

```text
HackatonStartupWeek/
  core_backend/                 # este repositorio
  refineryguard-analytics/      # Dockerfile del equipo Python
  frontend_implementation/      # opcional, se ejecuta aparte con Vite
```

En PowerShell, copia la plantilla solo si falta el archivo.

```powershell
if (!(Test-Path .env)) { Copy-Item .env.example .env }
```

En Bash puedes usar `test -f .env || cp .env.example .env`. Edita [.env.example](.env.example) **solo en tu copia local `.env`**.

| Variable | Configuración local |
| --- | --- |
| `DB_USER`, `DB_NAME`, `DB_PASSWORD` | Escoge la contraseña antes de iniciar PostgreSQL. En un volumen existente conserva las credenciales con las que se creó. |
| `DB_HOST`, `DB_PORT`, `DB_SSLMODE` | `postgres`, `5432`, `disable`. Si cambias el puerto publicado, el puerto interno sigue siendo 5432. |
| `NGINX_PORT`, `APP_PORT` | `8088` para los clientes y `8080` para Core. Ajusta los enlaces si cambias el primero. |
| `AUTH_COOKIE_SECURE`, `AUTH_EMAIL_LOOKUP_KEY` | `false` para HTTP local. Deja la segunda vacía para acceso por nombre de usuario. |
| `ANALYTICS_CONTEXT`, `ANALYTICS_URL` | `../refineryguard-analytics` y `http://analytics:8001`. Usa la ruta real del repositorio Python. |
| `ANALYTICS_TOKEN` | Sustituye el ejemplo por un secreto aleatorio. Compose lo inyecta en Core, worker y Analytics. Nunca lo envíes al navegador. |
| `ANALYTICS_LLM_ENABLED` | `0` para chat local sin credenciales externas. Para Gemini consulta la sección 9. |
| `WORKBOOK_IMPORT_TOKEN` | Vacío deshabilita la carga HTTP. La CLI funciona sin este token. |

Genera secretos diferentes para cada variable que lo necesite con `[Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N')` en PowerShell o `openssl rand -hex 32` en Bash. Mantén fuera de Git el Excel, las contraseñas y los archivos `.env`.

```sh
docker compose config --quiet
docker compose up -d --wait postgres
docker compose exec -T postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT version FROM core.schema_migrations ORDER BY version;"'
```

**Volumen nuevo**. PostgreSQL carga [las migraciones](migrations/) automáticamente. Deben aparecer `0001` a `0008`. Salta al arranque de servicios si ya las tienes.

**Volumen existente**. Ejecuta únicamente las que falten en orden. Si ya estás en `0007`, ejecuta solo la última línea. Para versiones anteriores a `0003` consulta la [guía de ingesta](docs/WORKBOOK_IMPORT.md). Conserva el volumen.

```sh
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0004_core_sessions.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0005_analysis_worker.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0006_operational_api.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0007_workflow.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0008_analysis_indicators.sql'
```

**Arranca los servicios** y comprueba que `GET /readyz` devuelve `200` con `postgres` y `schema` en `ok`.

```sh
docker compose up -d --build --wait
docker compose ps
curl -i http://localhost:8088/readyz
```

Para trabajar solo con sesiones y consultas puedes levantar `docker compose up -d --build postgres api nginx`. Para jobs y chat usa el conjunto completo. La raíz `/` devuelve `503` mientras Web siga deshabilitado en Compose. Usa `/docs/`. Para detener el entorno conservando los datos usa `docker compose down`.

## 2. Usuarios y Excel

Guarda el archivo del reto en `data/Hackathon_Datos_Reto_de_Bodegas.xlsx` o pasa su ruta absoluta. Desde PowerShell o Bash ejecuta el [asistente de configuración](scripts/setup-local.ps1).

```sh
pwsh -NoProfile -File scripts/setup-local.ps1 -WorkbookPath "data/Hackathon_Datos_Reto_de_Bodegas.xlsx"
```

El comando obtiene la conexión de Compose, verifica la migración, pide por separado la contraseña de cada cuenta faltante y muestra los permisos por rol. Usa contraseñas distintas de 12 a 256 bytes. La CLI almacena hashes Argon2id. Si ya creaste `bodega` y `adin`, el script conserva sus claves y sigue con las demás. Si una cuenta tiene otro rol o está desactivada, se detiene para evitar reasignarla. Los roles y permisos se crean con SQL. No hay registro público.

```sh
# Solo las ocho cuentas locales
pwsh -NoProfile -File scripts/setup-local.ps1

# Solo validar e importar. Repite el comando para probar la idempotencia
pwsh -NoProfile -File scripts/setup-local.ps1 -SkipUsers -WorkbookPath "data/Hackathon_Datos_Reto_de_Bodegas.xlsx"
```

La CLI ejecuta `go run ./cmd/importer -file <ruta> -validate-only` y luego la importación. Espera `validated`, `imported` y, al repetir el mismo archivo, `already_imported` con el mismo `batch_id`. Verifica los conteos antes de operar.

| Catálogo | Parámetros | Histórico | Compras | Planes | Políticas A/B/C verificadas |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 100 | 100 | 5400 | 411 | 143 | 70 |

En Postman también puedes usar `POST /api/v1/imports/workbook`. Define `WORKBOOK_IMPORT_TOKEN` de al menos 32 caracteres en `.env`, ejecuta `docker compose up -d api` y selecciona **Authorization → Bearer Token** con ese valor. En **Body → form-data** añade `file` de tipo **File** con el Excel. Deja que Postman genere el Content-Type. Espera `201` y luego `200` si repites. Al terminar vacía la variable y recrea la API. [Detalles de la ingesta](docs/WORKBOOK_IMPORT.md).

## 3. Roles y permisos

Todos los usuarios tienen `materials:read` para materiales, dashboard, proveedores, planes, reservas, listado de compras y chat. La tabla indica los permisos adicionales. Consulta `GET /api/v1/me` tras iniciar sesión para decidir qué controles habilitar. Core vuelve a verificar el permiso y el estado en cada petición.

| Usuario | Rol | Permisos adicionales | Acciones |
| --- | --- | --- | --- |
| `bodega` | WAREHOUSE | `inventory:write`, `purchases:events`, `reservations:consume` | Recibir pedidos, registrar movimientos y consumir reservas. |
| `adin` | ADIN | `policy:simulate`, `recommendations:read`, `recommendations:approve`, `recommendations:reject`, `policy:apply`, `alerts:read` | Analizar, aprobar o rechazar, aplicar PP/SM y consultar fallos propios. |
| `ingenieria` | ENGINEERING | `policy:simulate`, `recommendations:read`, `recommendations:validate`, `recommendations:reject`, `alerts:read` | Analizar y validar o rechazar en la etapa técnica. |
| `compras` | PROCUREMENT | `recommendations:read`, `purchases:write`, `purchases:events`, `tasks:read`, `alerts:read` | Emitir órdenes, actualizar promesas, informar retrasos y consultar tareas asignadas o del equipo. |
| `mantenimiento` | MAINTENANCE | `plans:write`, `reservations:write` | Crear, cambiar y cancelar planes, reservar y liberar. |
| `gerente` | MANAGER | `recommendations:read`, `recommendations:approve`, `recommendations:reject` | Aprobar el tope de precio unitario o rechazar en la etapa presupuestaria. |
| `auditor` | AUDITOR | `recommendations:read`, `tasks:read`, `tasks:monitor`, `alerts:read` | Supervisar tareas, retrasos y recomendaciones. |
| `admin` | ADMIN | `policy:simulate`, `recommendations:read`, `tasks:read`, `tasks:monitor`, `alerts:read` | Analizar y supervisar. Las aprobaciones siguen separadas por rol. |

## 4. Conectar Frontend

Usa rutas relativas `/api/v1`. El frontend ya incluye este proxy en desarrollo y en la vista previa. Puedes cambiar el destino con `CORE_PROXY_TARGET` y reiniciar Vite. El proxy conserva el Host original para que coincida con Origin. Con `changeOrigin: true` el login puede fallar con `403 ORIGIN_FORBIDDEN`.

```ts
server: {
  proxy: {
    '/api/v1': { target: 'http://127.0.0.1:8088', changeOrigin: false }
  }
}
```

Desde `frontend_implementation` ejecuta `npm install` y `npm run dev`. Abre la URL que indique Vite. El navegador conserva la cookie HttpOnly `rg_session` durante la sesión de ocho horas. Guarda el CSRF en memoria y recupéralo con `/me` al recargar. Ejemplo para un cliente TypeScript con sesión iniciada desde la misma aplicación.

```ts
async function core(path: string, init: RequestInit = {}) {
  const response = await fetch('/api/v1' + path, { ...init, credentials: 'include' })
  if (response.status === 204) return
  const data = await response.json()
  if (!response.ok) throw Object.assign(new Error(data.message), { status: response.status, ...data })
  return data
}

async function iniciar(identifier: string, password: string) {
  return core('/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ identifier, password })
  })
}

async function analizar(csrf: string, key: string) {
  return core('/analyses', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf, 'Idempotency-Key': key },
    body: JSON.stringify({ material_codes: ['MAT-018'], horizon_months: 12, iterations: 50, seed: 42 })
  })
}
```

Genera `crypto.randomUUID()` una vez por acción y conserva la clave junto al cuerpo para reintentos. Tras `iniciar` llama a `core('/me')` y usa `profile.permissions.includes('policy:simulate')` antes de habilitar el análisis. Consulta el job cada 2 segundos hasta llegar a un estado terminal. Para la bandeja de avisos, si tienes `alerts:read`, consulta `core('/alerts?unread=true')` cada 30 segundos mientras la vista esté activa. Usa `total` para el contador e `id` para deduplicar. Detén las consultas al salir o recibir `401`. No necesitas claves de Analytics ni de Gemini en Web.

## 5. Endpoints

Abre [Swagger UI](http://localhost:8088/docs/) y ejecuta **Session → POST /login → Try it out → Execute**. El navegador enviará la cookie. Copia `csrf_token` en el parámetro `X-CSRF-Token` de las escrituras. Para importar todas las rutas en Postman usa **Import → URL** con `http://localhost:8088/openapi.yaml` o selecciona [el archivo del contrato](contracts/v1/core.openapi.yaml). La colección manual contiene ejemplos de los flujos principales. Swagger se integra en la imagen de la API, así que tras cambiar el contrato ejecuta `docker compose up -d --build api`.

Las rutas siguientes parten de `http://localhost:8088/api/v1`, excepto las dos de salud. Todas las escrituras de sesión requieren CSRF, salvo el login. **K** indica que también requieren `Idempotency-Key` de 8 a 128 caracteres. **V** indica `expected_version` en el JSON. Los listados devuelven `page`, `page_size`, `total` e `items`. Por defecto usan `page=1&page_size=25`, con máximo 100. Para varios estados repite el parámetro, por ejemplo `?status=OPEN&status=PARTIALLY_RECEIVED`.

| Método y ruta | Acceso y entrada | Resultado habitual |
| --- | --- | --- |
| `GET /healthz` | Público, sin prefijo | 200, proceso vivo |
| `GET /readyz` | Público, sin prefijo | 200 o 503 según PostgreSQL y esquema |
| `POST /imports/workbook` | Bearer administrativo, multipart `file` | 201 importado o 200 repetido |
| `POST /login` | `identifier`, `password` | 200, cookie, perfil y CSRF |
| `GET /me` | Sesión | 200, permisos y CSRF vigente |
| `POST /logout` | Sesión y CSRF, sin cuerpo | 204, revoca la sesión |
| `GET /dashboard` | Todos | 200, fecha, capital COP, servicio por clase, órdenes y planes en riesgo |
| `GET /materials` | Todos, `q`, `class` A–E | 200, materiales y saldos |
| `GET /materials/{code}` | Todos | 200, política, proveedor, historia, órdenes abiertas y planes |
| `GET /suppliers` | Todos, `q` | 200, estado y plazos observados |
| `GET /plans` | Todos, `status` | 200, planes con líneas y versión |
| `POST /plans` | Mantenimiento, **K** | 201, plan ACTIVE |
| `PATCH /plans/{planId}` | Mantenimiento, **V**, fechas, líneas o estado | 200, nueva versión |
| `GET /plans/{planId}/reservations` | Todos, `status` | 200, ACTIVE, RELEASED o CONSUMED |
| `POST /plans/{planId}/reservations` | Mantenimiento, **K V** | 201, reserva activa |
| `POST /plans/{planId}/reservations/{reservationId}/release` | Mantenimiento, **K V** | 200, libera sin movimiento |
| `POST /plans/{planId}/reservations/{reservationId}/consume` | Bodega, **K V** | 200, consume y devuelve `movement_id` |
| `POST /analyses` | `policy:simulate`, **K** | 202, `job_id` y cabecera `Location` |
| `GET /jobs/latest` | Creador con `policy:simulate` | 200, último trabajo propio con sus parámetros, o 404 si no hay trabajos |
| `GET /jobs/{jobId}` | Creador del job | 200, estado, resultado o error |
| `GET /recommendations` | `recommendations:read`, `class`, `priority`, `status` | 200, lista priorizada |
| `GET /recommendations/{id}` | `recommendations:read` | 200, motivo, propuesta, estado y versión |
| `POST /recommendations/{id}/validate` | Ingeniería, **V** | 200, TECH_VALIDATED |
| `POST /recommendations/{id}/approve` | ADIN o Gerencia, **V** | 200, ADIN_APPROVED o BUDGET_APPROVED |
| `POST /recommendations/{id}/reject` | Ingeniería, ADIN o Gerencia en su etapa, **V** | 200, REJECTED |
| `POST /recommendations/{id}/apply-policy` | ADIN, **V**, REVIEW_POLICY aprobado | 200, EXECUTED |
| `GET /purchase-orders` | Todos, `status` | 200, órdenes y cantidades por línea |
| `POST /purchase-orders` | Compras, **K** | 201, orden OPEN con versión propia |
| `POST /purchase-orders/{id}/events` | Compras o Bodega según evento, **K V** | 201, evento y nueva versión de orden |
| `GET /inventory/movements` | `materials:read` | 200, historial paginado con saldo posterior y responsable |
| `POST /inventory/movements` | Bodega, **K** | 201, movimiento y saldo posterior |
| `GET /tasks` | Compras, Admin o Auditor, `status` | 200, OPEN, COMPLETED o CANCELLED |
| `GET /alerts` | `alerts:read`, `type`, `unread` | 200, JOB_FAILED propios y PURCHASE_DELAY visibles |
| `POST /alerts/{alertId}/read` | Usuario con acceso a la alerta, sin cuerpo | 200, `read_at` personal |
| `POST /assistant/chat` | Todos, pregunta y contexto | 200, proveedor, respuesta, citas y avisos |

## 6. Flujo en Postman

Crea una variable `base_url` con `http://localhost:8088`. En las solicitudes manuales usa `{{base_url}}/api/v1` antes de cada ruta. La colección ya incluye el prefijo. En la carpeta **API de Core** configura `identifier`, `password` y `material_code` para ejecutar el recorrido con ADIN. En **Operaciones por rol** ejecuta cada petición por separado, configura `role_identifier` y `role_password` para cambiar de cuenta y actualiza `operation_key` en cada operación nueva. Guarda contraseñas solo como valores locales. Usa el mismo host siempre. No mezcles `localhost` con `127.0.0.1`.

### A. Login y encabezados

Envía `POST {{base_url}}/api/v1/login` con **Body → raw → JSON**.

```json
{"identifier":"adin","password":"<contraseña local de adin>"}
```

Comprueba `200`, `role: ADIN`, `permissions` y la cookie `rg_session` en Postman. En **Scripts → Post-response** del login puedes guardar el token de la sesión actual.

```js
pm.test("Login correcto", () => pm.response.to.have.status(200))
if (pm.response.code === 200) pm.environment.set("csrf_token", pm.response.json().csrf_token)
```

En las escrituras usa `Content-Type: application/json` cuando haya JSON, `X-CSRF-Token: {{csrf_token}}` y, para las filas **K**, `Idempotency-Key: {{key}}`. Define `key` como texto fijo para cada intención, por ejemplo `analisis-mat018-001`. Para cambiar de usuario haz `POST /logout` con CSRF y sin cuerpo, después inicia sesión de nuevo y sustituye el CSRF. Verifica siempre `GET /me`. Usa **No Auth** en las rutas con cookie.

### B. Analizar MAT-018 como ADIN

Con el Excel recién importado, `GET /materials/MAT-018` muestra stock 0, tránsito 0, PP 2 y SM 5. Si ya recibiste la compra de la demo, tendrás stock 5 y el resultado puede cambiar. Reimportar el mismo Excel conserva esos movimientos. Elige otra recomendación de compra o una base de pruebas independiente para repetir el recorrido.

```http
POST {{base_url}}/api/v1/analyses
Content-Type: application/json
X-CSRF-Token: {{csrf_token}}
Idempotency-Key: analisis-mat018-001

{"material_codes":["MAT-018"],"horizon_months":12,"iterations":50,"seed":42,"mode":"OPERATING"}
```

Espera `202 QUEUED`. Guarda `job_id` y consulta `GET /jobs/{{job_id}}` con el usuario creador. El job pasa por `QUEUED` y `RUNNING` hasta `SUCCEEDED` o `FAILED`. Puede terminar antes de tu primera consulta. En caso de fallo revisa `error.code` y `GET /alerts?type=JOB_FAILED`. El worker reintenta fallos temporales hasta dos veces adicionales.

Busca en `result` la entrada de MAT-018. Con la carga inicial de la demo fue `BUY`, cantidad 5, prioridad `HIGH`, `PROPOSED`, versión 1. Un arreglo vacío también es válido si no hubo acciones. Guarda el `id` de la recomendación en `rec_id` y confirma con `GET /recommendations/{{rec_id}}`.

### C. Aprobaciones

Cada acción lleva la **última versión de la recomendación** y un motivo. El ejemplo supone que la compra requiere revisión técnica. Si `requires_technical` es `false`, pasa directamente a ADIN con la versión recibida y ajusta las siguientes.

| Cuenta y ruta POST | JSON de ejemplo | Estado esperado |
| --- | --- | --- |
| `ingenieria` · `/recommendations/{{rec_id}}/validate` | `{"expected_version":1,"reason":"Compatibilidad técnica verificada."}` | TECH_VALIDATED, v2 |
| `adin` · `/recommendations/{{rec_id}}/approve` | `{"expected_version":2,"reason":"Compra de cinco unidades por faltante proyectado."}` | ADIN_APPROVED, v3 |
| `gerente` · `/recommendations/{{rec_id}}/approve` | `{"expected_version":3,"reason":"Tope de la compra de prueba.","approved_unit_cost_cop":40000}` | BUDGET_APPROVED, v4 |

Los 40 000 COP son un **tope unitario de prueba**, independiente del costo de catálogo. Para probar un rechazo usa otra recomendación en la etapa correspondiente y `/recommendations/{id}/reject` con `{"expected_version":1,"reason":"No procede la compra."}`. Un rechazo es terminal.

### D. Orden, retraso y recepción

Con `compras`, `POST /purchase-orders` y una clave nueva. Usa un identificador de orden único. Ajusta fechas, proveedor, material, precio y cantidad al caso de tu base. La emisión debe ser hoy o antes en Bogotá.

```json
{
  "id":"OC-POSTMAN-MAT018-001",
  "supplier_id":"PV-10",
  "issued_on":"2026-12-12",
  "promised_on":"2026-12-30",
  "items":[{"material_code":"MAT-018","quantity_ordered":5,"unit_price_cop":40000,"recommendation_id":"{{rec_id}}"}]
}
```

Espera `201 OPEN` con versión **1 de la orden**. La recomendación pasa a `EXECUTED`. Guarda el ID en `order_id`. Los siguientes eventos se envían a `POST /purchase-orders/{{order_id}}/events` con una clave nueva por evento.

**Retraso opcional**. Como Compras envía el objeto siguiente. Para revisar una promesa usa `PROMISE_REVISED` y agrega `revised_eta` como fecha ISO. Cada evento incrementa la versión. Si registras el retraso, usa 2 y 3 en las recepciones siguientes.

```json
{"event_type":"DELAY_REPORTED","expected_version":1,"occurred_at":"{{$isoTimestamp}}","reason":"El proveedor informó un retraso."}
```

Consulta `GET /tasks?status=OPEN` y `GET /alerts?type=PURCHASE_DELAY&unread=true`. Debes ver una sola tarea por incidente abierto, aunque reportes de nuevo el retraso. `POST /alerts/{{alert_id}}/read` marca el aviso como leído solo para tu cuenta. La recepción completa retira la alerta y deja la tarea en `GET /tasks?status=COMPLETED`.

**Recepciones**. Cambia a `bodega`. Si omitiste el retraso, envía primero

```json
{"event_type":"RECEIPT_RECORDED","expected_version":1,"occurred_at":"{{$isoTimestamp}}","reason":"Recepción parcial de 2 unidades.","line_receipts":[{"line_no":1,"quantity_received":2}]}
```

Luego, con otra clave y la versión de la respuesta anterior

```json
{"event_type":"RECEIPT_RECORDED","expected_version":2,"occurred_at":"{{$isoTimestamp}}","reason":"Recepción final de 3 unidades.","line_receipts":[{"line_no":1,"quantity_received":3}]}
```

Verifica `GET /materials/MAT-018` y `GET /purchase-orders?status=RECEIVED`. En un escenario sin movimientos adicionales deberías ver

| Momento | `stock_on_hand` | `in_transit` | `inventory_position` |
| --- | ---: | ---: | ---: |
| Orden abierta | 0 | 5 | 5 |
| Primera recepción | 2 | 3 | 5 |
| Recepción final | 5 | 0 | 5 |

Para probar la idempotencia, reenvía la última petición con el **mismo usuario, clave, versión y cuerpo**. Sustituye `{{$isoTimestamp}}` por el instante exacto del evento original antes de repetirlo. Deben coincidir el ID del evento, `balances[0].id` y `balance_after=5`. Si cambias el contenido con la misma clave, espera `409`.

## 7. Planes y reservas

Prueba esta secuencia con MAT-018 si tienes cinco unidades libres. Cada POST de reservas requiere una clave nueva. `expected_version` siempre corresponde al **plan**. Conserva el `plan_version` de la respuesta para el siguiente paso.

1. Con `mantenimiento`, envía `POST /plans` con `{"planned_on":"2026-12-12","needed_on":"2026-12-30","items":[{"material_code":"MAT-018","quantity":2}]}`. Ajusta las fechas si hace falta. Guarda `id` en `plan_id`. Espera `201 ACTIVE` y versión 1.
2. Con el mismo usuario, envía `POST /plans/{{plan_id}}/reservations` con `{"expected_version":1,"material_code":"MAT-018","quantity":2,"reason":"Preparar la intervención."}`. Guarda `id` como `reservation_id`. Espera `201 ACTIVE` y `plan_version=2`.
3. Consulta `GET /plans/{{plan_id}}/reservations?status=ACTIVE` y `GET /materials/MAT-018`. Debes ver `stock_on_hand=5`, `reserved_qty=2` y `available_qty=3`. El tránsito no es reservable. Una reserva que supere el stock libre o la necesidad restante del plan devuelve `409`.
4. Elige **una** de las siguientes salidas para esta reserva.

| Acción | Petición y entrada | Resultado |
| --- | --- | --- |
| Liberar como Mantenimiento | `POST /plans/{{plan_id}}/reservations/{{reservation_id}}/release` con `{"expected_version":2,"reason":"Cambio de alcance."}` | RELEASED, físico 5, libre 5 |
| Cancelar como Mantenimiento | `PATCH /plans/{{plan_id}}` con `{"expected_version":2,"status":"CANCELLED"}` | Libera todas las reservas activas del plan |
| Consumir como Bodega | `POST /plans/{{plan_id}}/reservations/{{reservation_id}}/consume` con `{"expected_version":2,"reason":"Instalación en campo."}` | CONSUMED, movimiento único, físico 3, libre 3 |

Tras consumir o liberar todas las reservas, Mantenimiento puede enviar `PATCH /plans/{{plan_id}}` con `{"expected_version":3,"status":"EXECUTED"}`. Usa la versión real del plan. La ejecución con reservas activas devuelve `409`. El consumo de una reserva es completo. Si necesitas entregas parciales, crea reservas separadas.

Para una salida general sin reserva, Bodega usa `POST /inventory/movements` con su propia clave. Un consumo que deje el saldo por debajo de lo reservado devuelve `409`.

```json
{"material_code":"MAT-018","movement_type":"CONSUMPTION","quantity":1,"occurred_at":"{{$isoTimestamp}}","reason":"Salida de prueba sin reserva."}
```

También se admite `ADJUSTMENT` con `adjustment_direction` igual a `INCREASE` o `DECREASE` y `RECEIPT` para entradas sin orden. Si la recepción pertenece a una orden, regístrala exclusivamente por eventos de compra para actualizar el tránsito.

## 8. Aplicar una política

Busca en `GET /recommendations?status=PROPOSED` una acción `REVIEW_POLICY` con `proposed_policy` distinta de la política de `GET /materials/{code}`. La propuesta depende de Analytics y de los saldos. La compra de MAT-018 por sí sola no es un cambio de política.

1. Si `requires_technical=true`, Ingeniería usa `/validate` con motivo y versión. En A/B siempre se exige validación para cambiar PP/SM.
2. ADIN usa `/approve` con la nueva versión. Verifica `ADIN_APPROVED`.
3. ADIN envía `POST /recommendations/{{rec_id}}/apply-policy`. En este ejemplo hubo validación y aprobación.

```json
{"expected_version":3,"reason":"Aplicar los valores revisados de punto de pedido y stock máximo."}
```

El cuerpo solo contiene versión y motivo. Core recupera PP y SM de la propuesta guardada, comprueba las aprobaciones y la vigencia del análisis y registra el cambio en auditoría. Espera `200 EXECUTED`. Consulta el material y compara `policy.pp` y `policy.sm` con `proposed_policy`. Debe aumentar `policy.version`. Los cambios entran en vigor el día local de Bogotá y las revisiones del mismo día conservan el antes y después en auditoría.

Si desde el análisis cambió el stock o la política, la ejecución devuelve `409 RECOMMENDATION_STALE`. Vuelve a analizar con una clave nueva. Repetir una ejecución o aplicar una propuesta idéntica devuelve conflicto.

## 9. Chat local y Gemini

Prueba `POST /assistant/chat` con cookie y CSRF.

```json
{"question":"¿Cuál es el stock de MAT-018?","context":[{"evidence_id":"material:MAT-018","code":"MAT-018"}]}
```

Core consulta PostgreSQL y envía evidencia autorizada a Analytics. El cliente aporta referencias de materiales. Comprueba `provider`, `answer`, `evidence_ids` y `warnings`. Para este ejemplo debe citar `material:MAT-018`. Con `policy:simulate` el contexto también puede incluir riesgo y recomendación.

* Con `ANALYTICS_LLM_ENABLED=0` espera `provider: "local"`.
* Para la demo con datos ficticios, define `ANALYTICS_LLM_ENABLED=1` y `ANALYTICS_LLM_ALLOW_CHALLENGE=1` en el `.env` de Core. En el archivo indicado por `ANALYTICS_ENV_FILE` de Analytics configura `LLM_API_KEY`, `LLM_MODEL` y `LLM_BASE_URL` según la [guía de Analytics](docs/ANALYTICS_LOCAL_SMOKE.md). Ejecuta `docker compose up -d --build analytics`.
* Confirma `provider: "gemini"` en la respuesta pública. Un `200` también puede indicar respuesta local. Revisa los avisos, en particular `LLM_RATE_LIMIT`. Mantén el envío externo desactivado para datos sin autorización.

## 10. Pruebas y diagnóstico

```sh
go test ./...
go vet ./...
pwsh -NoProfile -File scripts/test_analysis_compose.ps1
```

La suite Compose crea un proyecto de prueba separado y elimina su propio volumen al terminar. Necesita libres los puertos 15439, 18084, 18089 y 18085. Cubre sesiones, permisos, CSRF, aislamiento de jobs, Python real, reintentos con mock, recuperación del lease, aprobaciones, alertas, tareas, reservas, consumos concurrentes, aplicación de políticas y provisión repetida de cuentas. El mock produce propuestas controladas para que la prueba de políticas sea repetible.

```sh
# Opcional, incluye importación doble y análisis del Excel
pwsh -NoProfile -File scripts/test_analysis_compose.ps1 -WorkbookPath "data/Hackathon_Datos_Reto_de_Bodegas.xlsx"

# Opcional, requiere Node y Newman en la ruta indicada
pwsh -NoProfile -File scripts/test_analysis_compose.ps1 -NewmanPath "node_modules/newman/bin/newman.js"

# Opcional, usa credenciales reales de Gemini y evidencia sintética. Consume cuota
pwsh -NoProfile -File scripts/test_analysis_compose.ps1 -LiveAssistant
```

| Síntoma | Qué revisar |
| --- | --- |
| 401 | Inicia sesión otra vez y comprueba la cookie del host y la ruta `/api/v1`. |
| 403 | Verifica rol y permisos en `/me`, el nuevo CSRF tras cambiar de usuario y el Host del proxy de Vite. |
| 404 | Confirma ID, ruta y acceso. Los jobs y sus avisos de fallo solo son visibles para su creador. |
| 409 | Vuelve a leer la versión y el estado. Comprueba disponibilidad, validaciones previas y que la clave corresponda al mismo cuerpo. |
| 422 | Revisa JSON, campos, fechas, cantidades positivas y longitud de la clave. |
| 429 | Respeta el tiempo de espera y evita reintentar el login en bucle. |
| 502 o 503 | Revisa `docker compose ps`, `/readyz` y `docker compose logs --tail 80 nginx api worker analytics`. En la raíz, comprueba si Web está habilitado. |

Para soporte comparte `code`, `message` y `request_id` del error, sin contraseñas, cookies ni tokens. Más información en [sesiones](docs/CORE_SESSION.md), [worker](docs/CORE_ANALYSIS.md), [operaciones](docs/CORE_OPERATIONS.md) y [contrato privado](contracts/v1/analytics.md).
