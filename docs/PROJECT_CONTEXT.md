# Contexto persistente — RefineryGuard Core

Actualizado: 2026-12-11. Zona de negocio: `America/Bogota`.

## Instrucción vigente y límite del alcance

El responsable indicó inicialmente que sus entregables eran los puntos **3, 4 y 5** del arranque del playbook. Luego pidió:

> Continua, con el proceso y con el contexto que debes guardar y deja pendiente los puntos dos en adelante.

El 2026-12-11 el responsable retomó parte del alcance: producir los contratos que usarán Web y Analytics, agregar Dockerfile, Compose de PostgreSQL, volumen persistente, migración SQL y red interna. Los contratos y fixtures de Core quedan en este repositorio. La actualización local de Compose activa PostgreSQL 16, el scaffold API y Nginx. Web y Analytics quedan comentados hasta la integración. El Compose aprobado versiona PostgreSQL, Core y Nginx para el entorno local. API de negocio, worker e integración de Core siguen pendientes. El importador usa el mapeo del Excel original del reto. Para el hackatón se acordó que Core gestionará el inicio de sesión con PostgreSQL cuando se retome el punto 5. Keycloak queda como opción para una etapa posterior.

Los Dockerfiles de Analytics y Web se consumen desde Core. Cualquier commit requiere autorización explícita del responsable. No asumir una licencia del equipo. El tag `contracts-v1.0.0` queda pendiente de revisión de Dev 2/3 y Dev 4.

## Fuente y objetivo

Fuente recibida: adjunto «Pasted text #1», playbook «Core, datos e infraestructura», responsable desarrollador 1, líder técnico e integración. El adjunto es de solo lectura y no se ha modificado.

Objetivo del sistema: detectar riesgo de faltante, recomendar una acción cuantitativa, obtener aprobación humana y permitir su ejecución con trazabilidad. Los datos del reto son sintéticos; no afirmar beneficios reales a partir de la demo.

### Estado observado al iniciar

- Core tenía Git inicializado, sin commits y sin código de aplicación.
- Remoto de Core: `https://github.com/Juan-Barraza/refineryguard-core.git`.
- Los contextos de build disponibles actualmente son `../refineryguard-analytics` y `../frontend_implementation`.
- Analytics tiene un esqueleto FastAPI con DTO provisionales `series`/`horizon`; **no coincide todavía** con el snapshot del playbook.
- Web tiene un esqueleto React/TypeScript con pantallas pendientes de integración.
- El Excel no estaba disponible en la primera revisión. El responsable lo entregó después junto con la guía de negocio en Word y el diagrama de despliegue.
- Docker CLI estaba instalado, pero el daemon no estaba disponible al comprobarlo. No afirmar que Compose se levantó.
- Falló la creación de un worktree: «An isolated worktree requires a local Git repository with at least one commit.» Tras la instrucción de continuar, se trabaja localmente en `feature/C01-core-scaffold`, sin crear un commit para sortear ese requisito.
- Al iniciar, las herramientas `memory_recall`, `memory_checkpoint` y `memory_remember` no estaban disponibles. Después se instaló `agent-memory` para Codex; el CLI `recall`/`checkpoint` funciona y el MCP quedó configurado en `.codex/config.toml`, aunque sus herramientas directas no se cargaron en la sesión que hizo esta verificación.

### Fuentes añadidas para integración

- Playbook `/02 Analítica predictiva e IA`, entregado en el adjunto `9cdf77bd-0a86-4d9e-82c0-a5cbb767757b/Texto pegado.txt`.
- Playbook `/03 Frontend y experiencia operativa`, entregado en el adjunto `578e8973-c090-405b-ad96-bbdbc735e55c/Texto pegado.txt`.
- El adjunto «Demand Analysis API: analytics and assistant» define el contrato privado provisional en [`analytics.md`](../contracts/v1/analytics.md).
- Los playbooks son contexto de diseño. Analytics tiene un prototipo FastAPI con endpoints privados y Dockerfile. Frontend tiene un scaffold React con Dockerfile. La integración con la API real de Core sigue pendiente.

## Arquitectura acordada en el playbook

| Repositorio | Responsable | Contenido previsto |
| --- | --- | --- |
| refineryguard-core | Dev 1 | Go/Fiber, PostgreSQL, migraciones, importador, worker, Keycloak, Nginx, contratos y Compose integrado |
| refineryguard-analytics | Dev 2 + Dev 3 | Python/FastAPI: pronóstico, riesgo, simulación, planificación y asistente |
| refineryguard-web | Dev 4 | React/TypeScript, cliente HTTP generado y pruebas E2E |

No crear un cuarto repositorio para MCP o infraestructura. Core mantiene el manifiesto de integración con versiones de imágenes y contratos.

Comunicación prevista:

```text
Navegador -> Nginx -> Web
                  -> Core /api/v1 -> PostgreSQL
                  -> Keycloak /auth
Core worker -> Analytics /internal/v1/analyze
Core API    -> Analytics /internal/v1/assistant
```

El diagrama refleja el diseño original del playbook. Para la demo, el navegador usará la sesión de Core descrita en el punto 5.

Web nunca llama directamente a Analytics. Analytics no recibe credenciales PostgreSQL ni modifica inventario. La sustitución de stub por motor real debe hacerse mediante `ANALYTICS_URL`.

## Alineación con la guía original del reto

La guía de negocio confirma las reglas RCA/PP/SM y el trabajo por fecha para D/E. La recomendación de referencia al corte sirve para comprobar reglas y datos. Para afirmar mejoras, comparar alternativas con demandas y supuestos de entrega equivalentes y separar desarrollo (dic-2021 a nov-2025) de evaluación (dic-2025 a nov-2026).

El diagrama adjunto describe la topología objetivo. Nginx recibe al navegador, Web consulta Core, Core gobierna PostgreSQL y llama a Analytics por REST privado. El LLM es opcional para explicar resultados. HTTPS y Keycloak/OIDC aparecen en el diseño de despliegue. La demo mantiene la decisión previa de autenticar usuarios en Core con sesiones PostgreSQL.

Con datos validados, Core conecta PostgreSQL, gestiona sesión y permisos, y publica `/readyz`, `/api/v1/me` y las consultas de materiales con stock físico y tránsito separados. El contrato privado de Analytics está alineado con FastAPI. Core usa un adaptador Go y un worker de análisis independiente. Core expone el flujo de aprobación, compras, inventario, planes y asistente. Queda la integración con Frontend. El scaffold actual sigue en la biblioteca estándar de Go. Fiber permanece como tecnología prevista para la API de negocio.

## Estado de los cinco puntos de arranque

| Punto | Entregable | Estado |
| --- | --- | --- |
| 1 | Tres repos, README, licencia del equipo, ignore, entorno de ejemplo, protección de main y revisión PR | Parcial en Core; licencia y protección clásica siguen sin resolver/verificar |
| 2 | Versiones Go/Python/Node/PostgreSQL, lockfiles, Dockerfiles multi-stage, CI sin secretos | Parcial para el scaffold pedido: Dockerfile Go y PostgreSQL Compose fijados; matriz completa y CI pendientes |
| 3 | Contrato público OpenAPI, contrato privado de Analytics, fixtures y tag `contracts-v1.0.0` | OpenAPI público y privado disponibles. El privado fija la revisión de Analytics. Tag pendiente. |
| 4 | Fixtures de análisis, material, recomendaciones, errores y assistant | Fixtures sintéticas para Web y ejemplos de análisis generados por Analytics |
| 5 | Compose, importación Excel, usuarios demo y pruebas de contrato/UI | Compose local declara cinco servicios activos. Core incluye sesiones, consultas operativas, cola y worker con lease. Queda la integración con Frontend. |

La estructura de módulos y servicios aún tiene directorios reservados. Las versiones elegidas para los contenedores del scaffold no fijan aún la matriz completa de Go/Python/Node/PostgreSQL ni dependencias de aplicación.

### Requisitos agregados desde los playbooks 02 y 03

#### Analytics (Dev 2 y Dev 3)

- Un servicio FastAPI, sin worker separado y sin conexión a PostgreSQL. Core controla jobs, snapshots, permisos y persistencia.
- Dev 2: baseline PP/SM, pronósticos (media 12m, SES, Croston/SBA/TSB), backtest temporal, simulación Monte Carlo, optimización y métricas.
- Dev 3: perfil de proveedores y lead time, riesgo probabilístico, planificación D/E, orquestación FastAPI y asistente con guards y evidencia.
- API privada: `POST /internal/v1/analyze` y `POST /internal/v1/assistant`; health y readiness separados. Core worker llama al servicio con token; Analytics no modifica inventario.
- En operación, RCA de referencia: A/B existente `max(consumo_36m/3, instalado×0.20)`; C existente usa consumo/3 si positivo, si no instalado×0.20; material nuevo usa instalado×0.10. Para ABC, `PP=max(1,ceil(RCA×lead_days/360))`, `SM=max(PP,ceil(RCA×años))`; para D/E no aplica PP/SM.
- Backtest de forecast: desarrollo dic-2021 a nov-2025, prueba dic-2025 a nov-2026; el conjunto de prueba no participa en entrenamiento ni selección del modelo. Registrar seed, snapshot, método, versión y supuestos.
- Costos y umbrales del playbook son hipótesis de experimentación; no presentarlos como garantías ni beneficios reales.
- Aceptación Analytics relevante: A01 70/70 casos de referencia, A02 nuevos/D/E, A03 benchmarks MAT-021/MAT-041, A04 sin fuga, A05/A06 forecast y selección, A07/A08 simulación reproducible, A09 restricciones de políticas, R01–R03 lead-time/D/E y L01 seguridad del asistente.

#### Frontend (Dev 4)

- React + TypeScript; Web llama exclusivamente a Core `/api/v1`. El cliente y los tipos se generan desde `core.openapi.yaml` y no se editan a mano.
- Primera ruta crítica: dashboard, recomendaciones, detalle material y login demo; luego flujo de jobs, compras, movimientos, planes y simulación.
- Roles: ADMIN, ADIN, ENGINEERING, PROCUREMENT, WAREHOUSE, MAINTENANCE, MANAGER y AUDITOR. Core aplica permisos y workflow; auditoría solo lectura y bodega no aprueba.
- Sesión BFF con cookie segura y CSRF, sin tokens en `localStorage`; estados 401/403/409/422/429/503 y datos obsoletos tienen manejo explícito.
- Aceptación frontend: F01 material/filtros y MAT-005/MAT-021; F02 roles/permisos; F03 job 202→terminal; F04 errores y conflictos; F05 simulación/supuestos; F06 compras/planes; F07 asistente/fallback/evidencia.
- Datos, series y escenarios en los mocks deben identificarse; no inventar resultados ni presentar simulaciones como ahorro real.

#### Contratos Core en el repositorio

- `contracts/v1/core.openapi.yaml` es el contrato público de Core para Frontend.
- El [OpenAPI privado](../contracts/v1/analytics.openapi.yaml) fija la revisión del repositorio Python y conserva sus esquemas. La [guía de integración](../contracts/v1/analytics.md) define el mapeo de snapshot y las comprobaciones de respuesta. El contrato privado usa esquema `1.0`, hasta 1000 iteraciones y 24 meses, y representa importes como cadenas. La adaptación entre los DTO de Core y Analytics queda para la integración.
- Las fixtures de `contracts/v1/fixtures/` son sintéticas. El subdirectorio `analytics/` contiene los ejemplos privados.
- Core usa session cookie + CSRF para escrituras y token de servicio para Analytics. El nombre `rg_session`, los límites numéricos de v1 y varios campos públicos se concretaron en el contrato y requieren confirmación de consumidores antes del tag.

#### Docker/PostgreSQL pedidos para Core

- El `compose.yaml` local declara PostgreSQL 16, API Core, worker, Nginx y Analytics en la red bridge `refineryguard-net`. Analytics se puede probar por loopback con el LLM desactivado por defecto. Web queda comentado. Nginx enruta la API pública y resuelve Web al recibir una petición. La ruta de Keycloak se retiró del despliegue local.
- PostgreSQL usa `postgres_data` y monta `migrations/` de solo lectura. La API espera el healthcheck de PostgreSQL.
- `docker compose --env-file .env.example config` resuelve los tres servicios activos del Compose local. El acceso al motor Docker devolvió permiso denegado. Quedan por comprobar el arranque, la migración y el enrutamiento en ejecución.
- El archivo `.env.example` documenta las claves de Compose y Git ignora el `.env` local.
- La migración `0001_core_schema.sql` contiene tablas base, no importa Excel ni crea usuarios demo. Los scripts del entrypoint solo se ejecutan con un volumen de datos vacío; el runner de migraciones persistentes queda pendiente de la API.

### Verificación actual del punto 1 — 2026-12-11

- Core: existen `README.md`, `.gitignore`, `.env.example` y `.github/PULL_REQUEST_TEMPLATE.md`; el remoto `origin` está configurado. No existe `LICENSE` y el equipo no ha decidido una licencia. La rama local sigue en `feature/C01-core-scaffold` y no tiene commits.
- Analytics y Web se inspeccionaron solo en lectura, sin cambios: ambos están limpios en `main` con `origin` configurado. Analytics tiene `.gitignore` y `.env.example`, pero no README, LICENSE ni plantilla PR. Web tiene `.gitignore`, pero no README, LICENSE, `.env.example` ni plantilla PR.
- La GitHub API confirmó que los tres repositorios son públicos y tienen `main` como rama predeterminada. El remoto de Core está vacío; Analytics y Web sí tienen contenido publicado. Los listados de rulesets devuelven `[]` en los tres repositorios. La consulta de protección clásica de `main` devuelve HTTP 403 por falta de permiso administrativo de la integración, así que no se puede concluir si hay protección clásica activa. No afirmar que esté configurada.
- En Core, `gofmt -d cmd/api/main.go` no mostró diferencias y `go build -o .cache/core-scaffold.exe ./cmd/api/main.go` terminó correctamente. Smoke local: `GET /healthz` y `HEAD /healthz` devolvieron 200; `POST /healthz`, 405; `/api/v1/materials` y `/readyz`, 404, según el alcance del scaffold.
- Los repositorios Analytics y Web no se modificaron. No se creó commit ni se hizo push. Los puntos 2–5 siguen diferidos.

## Requisitos a conservar para los puntos 3 y 4

### Diseño previo del contrato privado de análisis

Estos puntos registran el diseño del playbook. Para el formato que ofrece Analytics actualmente, usa el [OpenAPI privado](../contracts/v1/analytics.openapi.yaml) y su [guía de integración](../contracts/v1/analytics.md).

- `POST /internal/v1/analyze`, versión de esquema `1.0`.
- Request: `schema_version`, `run_id`, `as_of`, `seed`, `horizon_months`, `iterations`, `mode`, `snapshot_hash`, `costs`, `materials`, `orders`, `plans`.
- Lotes de 1–100 materiales; límites, tipos, campos obligatorios y enums explícitos en OpenAPI.
- Fechas `YYYY-MM-DD`, timestamps UTC, dinero COP entero, cantidades según unidad; `null` significa no observado.
- Cada material contiene código, clase, unidad, condición de nuevo, cantidad instalada, plazo nominal, costo, proveedor, stock, política e histórico.
- Histórico: mes, demanda, consumo, stock inicial/final, entradas, faltante, tránsito, PP y SM.
- OC: identificadores, material, proveedor, fechas, cantidades ordenadas/recibidas, precio, estado, plan y `nominal_lead_days`. Incluir OC conocidas de otros materiales cuando se requiera estimar proveedor.
- Planes: identificadores, material, fechas de planificación/necesidad, cantidad, estado, ejecución y cancelación.
- Orden estable de listas; snapshot inmutable al corte; no filtrar demanda futura al pronosticador en backtest.
- Respuesta correlacionada por `schema_version`, `run_id` y `snapshot_hash`, con `model_version`, `results` y `warnings`.
- Resultado: forecast, riesgo, propuesta, acción, fecha límite, prioridad, motivos, validación técnica, simulación y `plan_actions`.
- Para D/E, forecast y propuesta son `null`; conservar acciones por plan.
- `p_shortage` y `service` en `[0,1]` o `null`. Simulación con baseline/candidate, iteraciones y seed.
- El ejemplo mínimo del playbook usa `MAT-TEST`, clase B, material nuevo, stock 0, PP/SM 1, y advertencia `INSUFFICIENT_DATA`. Es una fixture de forma, no una predicción real.

### API pública prevista

- Perfil: `GET /api/v1/me`.
- Materiales: listado paginado, filtro de clase y detalle por código.
- Dashboard, proveedores y planes.
- `POST /api/v1/analyses` devuelve 202 con job `QUEUED`; consulta por `GET /api/v1/jobs/{id}`.
- Jobs: `QUEUED`, `RUNNING`, `SUCCEEDED`, `FAILED`.
- Recomendaciones: lista, detalle, validación técnica, aprobación y rechazo con motivo y versión.
- Órdenes de compra y eventos; movimientos de inventario; crear y modificar planes.
- `POST /api/v1/assistant/chat`: Core verifica permisos y construye contexto autorizado antes de llamar a Analytics.
- Errores: 422 validación, 401 autenticación, 403 permisos, 409 conflicto/transición y 503 indisponibilidad. La forma exacta del error está pendiente de contrato.

### Fixtures previstas

- Los ejemplos privados de análisis y asistente están en [`analytics.md`](../contracts/v1/analytics.md).
- `material-detail.json` y `recommendations.json`.
- Casos de error y request/response de assistant.
- Validación automatizada contra los esquemas y prueba del stub con los mismos DTO.
- Core es dueño del contrato; Dev 2 revisa Analytics y Dev 4 revisa el contrato público. Python y Web deben fijar el mismo tag/commit. Cambio incompatible: nueva versión mayor.

## Requisitos a conservar para el punto 5

### Importación y datos

El punto 02 del playbook tiene las migraciones 0001–0003 y un importador Go. La [guía de importación](WORKBOOK_IMPORT.md) describe el mapeo, la validación sin base y el modo de carga. El punto 03 tiene el contrato privado alineado. El punto 04 habilita el worker, la cola y consultas operativas. Consulta la [guía de análisis](CORE_ANALYSIS.md).

- DATA-01 con el Excel original en PostgreSQL 16 aislado: 100 materiales, 100 parámetros, 5.400 filas de historia, 411 compras y 143 planes. Son 90 códigos con 60 meses y 10 nuevos sin historia. La segunda carga devuelve el mismo lote y conserva conteos, saldos y marcas de actualización de materiales.
- DATA-02 con el Excel original: coinciden las 70 políticas A/B/C, incluso PP teórico decimal, PP operativo, SM y cantidad sugerida. Los 30 códigos D/E conservan cantidad instalada y PP/SM nulos. El rollback por error de reconciliación se comprobó previamente con un caso sintético.
- MAT-005: stock 1, PP 1, SM 1, compra 0. MAT-018: nuevo, stock 0, PP 2, SM 5, compra 5. MAT-021: stock 0 y tránsito 3 separado, PP 1, SM 6, compra de referencia 0.
- Compras al corte: 385 recepciones y 26 órdenes abiertas. Se concilió el stock físico con el cierre de noviembre, y el tránsito de Parametros con las líneas abiertas. El Excel original se leyó desde el Escritorio y se usó en una base temporal.

Fuente entregada: `Hackathon_Datos_Reto_de_Bodegas.xlsx`.

| Hoja | Filas esperadas | Destino previsto |
| --- | ---: | --- |
| Catalogo | 100 | Materiales, proveedores y relación material/proveedor |
| Parametros | 100 | Políticas y saldos físicos |
| Historico_mensual | 5400 | Historia mensual única por material/mes |
| Compras | 411 | OC, ítems y recepciones |
| Planes | 143 | Planes y necesidades de materiales |

- Guia/Diccionario son documentación, no tablas transaccionales.
- Corte de inventario 2026-11-30; políticas vigentes 2026-12-01.
- Staging, validación de claves/nulos/duplicados, transacción, upsert por clave estable y reconciliación.
- SHA-256 y versión del importador; repetir el archivo no altera conteos ni saldos. Error de fila revierte el lote.
- No sumar histórico sobre el stock de corte ni duplicar compras en tránsito.
- Historial: faltante = demanda − consumo; stock final = inicial + entradas − consumo.
- Se esperan 90 materiales con 60 meses y 10 nuevos sin historial.
- Verificar PP/SM y cantidad para los 70 A/B/C; D/E sin PP/SM. Casos del playbook: MAT-005 PP=SM=1 y compra 0; MAT-018 PP=2, SM=5 y compra 5.
- No inventar encabezados exactos sin inspeccionar el Excel/Diccionario. Cualquier dataset de demo debe identificarse como sintético y separado del import real.

### Infraestructura local y demo

- Servicios previstos para la demo: PostgreSQL, migraciones, API, worker, Analytics stub, Web y Nginx.
- El stub no necesita DB de Python y se sustituye por `ANALYTICS_URL`.
- Migraciones antes de la API; health y readiness separados; configuración de desarrollo identificada como local.
- Ajustar los contextos relativos a los nombres locales existentes antes de integrar los tres repos.
- El Compose local publica el puerto de PostgreSQL para desarrollo. Analytics se comunica con Core por la red de Compose y se puede probar desde el host por loopback. Nginx bloquea `/internal/`.
- El arranque y smoke deben probar el flujo UI antes del motor real. No confundir respuestas estáticas con análisis real.

### Autenticación del hackatón

Decisión aprobada por el responsable. El primer corte de Core incluye [inicio de sesión, perfil y materiales](CORE_SESSION.md).

- Guardar un hash Argon2id por contraseña con salt aleatorio por cuenta. Provisionar las cuentas demo mediante configuración local y mantener sus credenciales fuera de Git y de los logs.
- Si se habilita el ingreso por correo, usar un índice ciego `HMAC-SHA-256(clave, correo_normalizado)` con restricción única. Aplicar la misma normalización al provisionar y al ingresar. Recalcular el HMAC para localizar la cuenta y verificar luego la contraseña con Argon2id. El HMAC no permite recuperar el correo. Si la demo no necesita mostrarlo ni enviar mensajes, basta con guardar el índice.
- Leer la clave de búsqueda de `AUTH_EMAIL_LOOKUP_KEY`. Requerir una clave aleatoria de al menos 32 bytes, codificada en Base64, cuando se habilite el correo. Guardarla fuera de Git y de PostgreSQL. Rechazar una clave ausente o inválida y mantenerla estable durante el entorno. Cambiarla requiere recalcular los índices a partir de los correos originales o volver a provisionar las cuentas demo.
- En el login, limitar intentos por cuenta y por IP y usar un mensaje genérico para credenciales inválidas. Antes de emitir la sesión, verificar la contraseña, el estado activo de la cuenta y los roles habilitados. Core lee los roles de PostgreSQL.
- Crear una sesión con vencimiento en PostgreSQL y guardar solo el hash de su identificador aleatorio. La cookie `rg_session` contiene el identificador opaco y usa `HttpOnly`, `SameSite` y `Secure` bajo HTTPS. Validar CSRF en las escrituras e invalidar la sesión en PostgreSQL al cerrar sesión.
- Definir las rutas de inicio y cierre de sesión en el contrato público al implementar. Mantener `GET /api/v1/me` para identidad y roles. El middleware valida la sesión y el permiso exigido en cada petición protegida. Core comprueba además el permiso sobre el recurso y el estado de la operación cuando corresponda.
- Preparar como mínimo cuentas demo de Bodega (`WAREHOUSE`) y `ADIN`. Bodega consulta inventario. ADIN puede aprobar una recomendación cuando la transición lo permite. Verificar que el límite de intentos se aplica, que una sesión cerrada deja de funcionar y que Bodega recibe `403` si intenta aprobar directamente por API.
- El inicio de sesión de la demo usa únicamente Core y PostgreSQL. JWT para usuarios y Keycloak quedan para una etapa posterior. Analytics conserva su autenticación de servicio separada.

## Reglas para integración posterior, fuera de esta fase

- Worker con `FOR UPDATE SKIP LOCKED`, lease, timeout inicial 120 s y máximo 2 reintentos para 429/5xx/timeouts; no reintentar 4xx de validación.
- Resultado único por `run_id`; comprobar ID/hash antes de persistir. Cambios de stock o política vuelven la recomendación STALE antes de aprobar.
- Workflow: PROPOSED -> TECH_VALIDATED cuando corresponda -> ADIN_APPROVED -> BUDGET_APPROVED cuando aplique -> EXECUTED. REJECTED y STALE terminales.
- Bodega no aprueba; cambios críticos A/B requieren validación; no saltar ADIN. Auditoría con actor, motivo, fecha, versión y antes/después.
- Si se adopta un proveedor de identidad más adelante, evaluar OIDC Authorization Code + PKCE con Core, MFA para roles privilegiados y validación de tokens. Mantener la sesión del navegador en Core y la autorización por recurso y estado.
- TLS y autenticación de servicio para Analytics; hardening productivo fuera del scaffold.

## Cómo retomar

1. Leer este archivo y las instrucciones locales antes de modificar Core.
2. Verificar el arranque de Compose cuando el motor Docker esté disponible y se haya creado el `.env` local.
3. No convertir carpetas vacías en evidencia de implementación.
4. Al retomar el punto 2, definir Go/Fiber y matriz de versiones, módulo/dependencias, imágenes y CI.
5. Al retomar 3–4, cerrar DTO con los otros equipos, validar fixtures y recién entonces preparar el tag contractual.
6. Al retomar el punto 5, implementar la autenticación demo acordada y comprobar los permisos de Bodega y ADIN. Obtener el Excel real y verificar la importación, el arranque de Compose y el flujo de la demo.

## Carga HTTP del Excel

Core publica `POST /api/v1/imports/workbook`. La API y la CLI comparten el importador de Excel, las validaciones y la transacción idempotente en PostgreSQL. La ruta recibe una sola parte `file` por multipart, hasta 32 MiB, y se habilita con `WORKBOOK_IMPORT_TOKEN` para tareas administrativas locales. Cuando llegue el login, se revisará el acceso por roles. `cmd/api/main.go` monta el router general de `http/routers` y delega en `http/handlers`.

## Evidencia histórica del scaffold

Validado localmente el 2026-12-11:

- Formato aplicado con `gofmt` y compilación correcta con `go build -o .cache/core-scaffold.exe ./cmd/api/main.go`.
- `GET /healthz`: 200, con `status=ok`, `service=refineryguard-core` y `mode=scaffold`.
- `HEAD /healthz`: 200, sin cuerpo.
- `POST /healthz`: 405.
- `GET /api/v1/materials` y `GET /readyz`: 404, coherente con funcionalidad todavía pendiente.
- El proceso temporal del smoke se detuvo al terminar.
- Sin errores reportados por el editor en la entrada de API.
- Verificado que Git ignora caché, configuración local y Excel, pero permite el entorno de ejemplo y el marcador del directorio de datos.

No se ejecutaron pruebas de contratos, importación, DB, UI, autenticación ni Compose porque corresponden a los puntos diferidos. No se creó commit ni tag ni se hizo push.
