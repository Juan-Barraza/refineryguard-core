# RefineryGuard Core

Core es la autoridad sobre datos, políticas, permisos y trazabilidad. Web se comunica solo con Core; Analytics recibe snapshots de Core y devuelve cálculos sin acceder a PostgreSQL ni mutar inventario.

## Alcance de esta fase

- Contratos de integración para Core→Web y Core→Analytics en [`contracts/v1`](contracts/v1/README.md).
- Fixtures contractuales sintéticas para generación de clientes y validación.
- Dockerfile del healthcheck scaffold de Core.
- La versión local de Compose prepara PostgreSQL 16, el scaffold de la API, Keycloak y Nginx en la red bridge `refineryguard-net`. PostgreSQL usa un volumen persistente y monta las migraciones SQL.
- Migración inicial del esquema Core.

La API de negocio, el worker, el importador de Excel y la integración de Core con PostgreSQL, Analytics y Keycloak siguen pendientes.

## Contratos compartidos

- `contracts/v1/core.openapi.yaml`: API pública prevista en `/api/v1`; consumidor: Frontend.
- [Contrato provisional de Analytics](contracts/v1/analytics.md) para las llamadas privadas de Core a `/internal/v1`.
- `contracts/v1/fixtures/` contiene ejemplos sintéticos de la API pública. El contrato privado incluye sus propios ejemplos.

Los contratos deben revisarse con Dev 2/3 (Analytics) y Dev 4 (Frontend) antes de fijar el tag `contracts-v1.0.0`. Las rutas públicas de negocio aún no existen en este scaffold.

## Servicios locales con Docker Compose

Los pasos de esta sección describen la actualización local de `compose.yaml`, que está pendiente de commit. La versión registrada en Git aún usa `REDIS_PORT`.

Requiere Docker Desktop con el motor activo y Docker Compose v2. Crea `.env` en la raíz con las claves de [`.env.example`](.env.example). Elige los valores de `DB_PASSWORD`, `ANALYTICS_TOKEN` y `KEYCLOAK_ADMIN_PASSWORD`. Git ignora el archivo local. `WEB_CONTEXT` y `ANALYTICS_CONTEXT` apuntan a los repositorios vecinos y se pueden ajustar.

```powershell
docker compose up -d --build
docker compose ps
```

La entrada local es `http://localhost:8088` con el valor de ejemplo de `NGINX_PORT`. Nginx dirige `/api/v1/` y `/healthz` a Core y `/auth/` a Keycloak. Usa `localhost` para Keycloak, que coincide con su hostname configurado. `DB_PORT` y `APP_PORT` son los puertos directos de PostgreSQL y Core.

Web y Analytics se dejan comentados hasta hacer pruebas de integración. Mientras Web está apagado, Nginx devuelve `503` en `/`. Al habilitarlo, esa ruta sirve Frontend. Al habilitar Analytics, estará disponible en `http://analytics:8001` dentro de Compose.

La API arranca después del healthcheck de PostgreSQL. Keycloak usa almacenamiento local persistente en `keycloak_data` en modo desarrollo. El administrador inicial sale de `.env`; el realm del proyecto y los usuarios demo están pendientes.

El volumen `postgres_data` conserva los datos. Compose monta `migrations/` de solo lectura en `/docker-entrypoint-initdb.d`. Si inicializaste un volumen con PostgreSQL 18, consérvalo separado del nuevo volumen de PostgreSQL 16.

La imagen oficial de PostgreSQL ejecuta los `.sql` montados solo al inicializar un volumen vacío. Cambiar un archivo de migración no vuelve a ejecutarlo en una base ya creada. La API todavía no contiene un runner versionado para aplicar futuras migraciones sobre una base persistente; ese runner se agregará con la integración de Core.

Para detener el servicio sin borrar datos:

```powershell
docker compose down
```

No uses `docker compose down -v` si quieres conservar la base.

## Dockerfile del scaffold API

[`infra/Dockerfile`](infra/Dockerfile) compila `./cmd/api` con Go y ejecuta el binario con el usuario `appuser` en Alpine. Compose convierte `APP_PORT` en `HTTP_ADDR` para que el servidor escuche dentro del contenedor.

## Healthcheck actual

El scaffold actual expone solo `GET` y `HEAD /healthz` y usa la biblioteca estándar de Go. En desarrollo directo:

```powershell
$env:HTTP_ADDR = '127.0.0.1:8080'
go run ./cmd/api/main.go
```

Respuesta:

```json
{"status":"ok","service":"refineryguard-core","mode":"scaffold"}
```

Este endpoint confirma que el proceso responde; no valida PostgreSQL, identidad ni Analytics. `/readyz` y las rutas de negocio aún no están implementadas.

## Base de datos inicial

[`migrations/0001_core_schema.sql`](migrations/0001_core_schema.sql) define el esquema inicial para proveedores, materiales, saldos, políticas, historia mensual, compras, planes, jobs, recomendaciones, movimientos y auditoría. No importa datos del reto ni crea usuarios demo. El Excel `Hackathon_Datos_Reto_de_Bodegas.xlsx` no está en el workspace.

## Seguridad y datos

- Mantener secretos en `.env` local o un secret store; nunca en Git.
- No tratar las fixtures sintéticas como datos importados ni como resultados reales.
- Core valida permisos, versiones y workflow; el asistente solo explica evidencia autorizada.

## Estado de revisión

- Rama local: `feature/C01-core-scaffold`.
- Licencia pendiente de decisión del equipo.
- Protección clásica de `main` no verificable con la integración GitHub disponible; no hay rulesets publicados.
- Puntos 2–5 se retoman parcialmente por instrucción del responsable solo para contratos y servicios locales descritos aquí. No modificar Analytics ni Web.

