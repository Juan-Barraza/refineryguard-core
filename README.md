# RefineryGuard Core

Core administra inventario, políticas y permisos. En desarrollo, Docker Compose levanta PostgreSQL, la API Go, el worker, Analytics y Nginx. El Excel del reto se carga en PostgreSQL mediante la CLI o un endpoint administrativo.

## 1. Levanta Core

Requisitos: Docker con Compose v2 y Go 1.26. Ejecuta los comandos en la raíz del repositorio. Copia [`.env.example`](.env.example) a `.env` si aún no existe y elige una contraseña propia para `DB_PASSWORD`. Para la demo con nombre de usuario, deja `AUTH_EMAIL_LOOKUP_KEY=` vacío. Mantén las contraseñas, el token y el Excel fuera de Git.

```sh
docker compose config --quiet
docker compose up -d --build
docker compose ps
```

Con los puertos de ejemplo, abre [`/healthz`](http://localhost:8088/healthz) para comprobar Core a través de Nginx y [`/readyz`](http://localhost:8088/readyz) para comprobar PostgreSQL y las migraciones. Ambos deben responder `200`. Analytics arranca con Compose. Frontend se habilitará al integrarlo. Por ahora, `/` devuelve `503`.

### Si ya tienes un volumen de PostgreSQL

Un volumen nuevo aplica las migraciones automáticamente. En uno existente, consulta cuáles están aplicadas:

```sh
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT version FROM core.schema_migrations ORDER BY version;"'
```

Deben figurar `0001` a `0006`. Si tienes un volumen existente, ejecuta únicamente los archivos que falten, en orden. Si faltan versiones anteriores, sigue la [guía de migraciones](docs/WORKBOOK_IMPORT.md).

```sh
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0004_core_sessions.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0005_analysis_worker.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0006_operational_api.sql'
```

## 2. Crea Bodega y ADIN y valida la carga

Guarda el archivo del reto en `data/Hackathon_Datos_Reto_de_Bodegas.xlsx`. Usa uno de los bloques siguientes. Cada bloque toma la conexión local de Compose, pide una contraseña distinta de al menos 12 bytes para cada cuenta y usa la CLI para validar y cargar el Excel. La provisión se hace una vez por cuenta. Si las cuentas ya existen, ejecuta solo la parte de ingesta con `DATABASE_URL` configurada.

### PowerShell

```powershell
$config = docker compose config --format json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0) { throw 'No se pudo leer la configuración de Compose.' }
$postgres = $config.services.postgres
$db = $postgres.environment
$port = ($postgres.ports | Where-Object { $_.target -eq 5432 } | Select-Object -First 1).published
$user = [uri]::EscapeDataString($db.POSTGRES_USER)
$password = [uri]::EscapeDataString($db.POSTGRES_PASSWORD)
$name = [uri]::EscapeDataString($db.POSTGRES_DB)
$env:DATABASE_URL = "postgresql://${user}:${password}@127.0.0.1:${port}/${name}?sslmode=disable"
Remove-Variable config, postgres, db, password

try {
    foreach ($account in @(
        @{ Username = 'bodega'; Name = 'Bodega'; Role = 'WAREHOUSE' }
        @{ Username = 'adin'; Name = 'ADIN'; Role = 'ADIN' }
    )) {
        $secret = Read-Host "Contraseña de $($account.Username)" -AsSecureString
        try {
            $env:AUTH_DEMO_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
            go run ./cmd/provision-user -username $account.Username -name $account.Name -role $account.Role
            if ($LASTEXITCODE -ne 0) { throw "No se pudo crear $($account.Username)." }
        } finally {
            Remove-Item Env:AUTH_DEMO_PASSWORD -ErrorAction SilentlyContinue
            Remove-Variable secret -ErrorAction SilentlyContinue
        }
    }

    $excel = 'data/Hackathon_Datos_Reto_de_Bodegas.xlsx'
    go run ./cmd/importer -file $excel -validate-only
    if ($LASTEXITCODE -ne 0) { throw 'Falló la validación del Excel.' }
    go run ./cmd/importer -file $excel
    if ($LASTEXITCODE -ne 0) { throw 'Falló la importación del Excel.' }
    go run ./cmd/importer -file $excel
    if ($LASTEXITCODE -ne 0) { throw 'Falló la segunda importación.' }
} finally {
    Remove-Item Env:DATABASE_URL -ErrorAction SilentlyContinue
}
```

### Bash

Este bloque también requiere Python 3 para leer la configuración de Compose y codificar la contraseña de PostgreSQL en la URL.

```bash
(
  set -euo pipefail

  DATABASE_URL=$(docker compose config --format json | python3 -c '
import json, sys
from urllib.parse import quote
postgres = json.load(sys.stdin)["services"]["postgres"]
env = postgres["environment"]
port = next(p["published"] for p in postgres["ports"] if int(p["target"]) == 5432)
user, password, db = (quote(env[k], safe="") for k in ("POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB"))
print(f"postgresql://{user}:{password}@127.0.0.1:{port}/{db}?sslmode=disable")
')
  export DATABASE_URL

  provision() {
    local password
    read -r -s -p "Contraseña de $1: " password
    printf '\n'
    AUTH_DEMO_PASSWORD="$password" go run ./cmd/provision-user -username "$1" -name "$2" -role "$3"
  }

  provision bodega Bodega WAREHOUSE
  provision adin ADIN ADIN

  excel=data/Hackathon_Datos_Reto_de_Bodegas.xlsx
  go run ./cmd/importer -file "$excel" -validate-only
  go run ./cmd/importer -file "$excel"
  go run ./cmd/importer -file "$excel"
)
```

En una base nueva, espera `validated`, luego `imported` y finalmente `already_imported` con el mismo `batch_id`. Si el archivo ya estaba cargado, ambas cargas devuelven `already_imported`. El Excel original debe dar **100 materiales, 100 parámetros, 5.400 registros históricos, 411 compras, 143 planes y 70 políticas A/B/C verificadas**.

La CLI usa las credenciales de PostgreSQL. Si prefieres cargar desde Postman, sigue la [guía del endpoint de importación](docs/WORKBOOK_IMPORT.md#carga-desde-la-api) para configurar el token administrativo temporal.

## Documentación interactiva

Con Compose en ejecución, abre [Swagger UI](http://localhost:8088/docs/) o consulta el [YAML de OpenAPI](http://localhost:8088/openapi.yaml). La imagen de Core incluye el visor y sirve el contrato del repositorio. Para probar rutas protegidas desde el visor, ejecuta primero `POST /api/v1/login` en la misma página para establecer la cookie.

## 3. Comprueba el flujo HTTP

1. En Postman, envía `POST http://localhost:8088/api/v1/login` con `Content-Type: application/json` y el cuerpo `{"identifier":"bodega","password":"<tu contraseña>"}`.
2. Conserva la cookie `rg_session` y consulta `GET /api/v1/me`. Bodega debe tener el rol `WAREHOUSE` y el permiso `materials:read`.
3. Consulta `GET /api/v1/materials` y `GET /api/v1/materials/MAT-021`. MAT-021 debe mostrar stock físico **0**, tránsito **3** y posición **3**.
4. Para salir, envía `POST /api/v1/logout` con la cookie y el header `X-CSRF-Token` usando el `csrf_token` de `/me`. Debe devolver `204`. Si consultas `/me` otra vez, debe devolver `401`.

Consulta la [guía de sesiones](docs/CORE_SESSION.md), el [OpenAPI de Core](contracts/v1/core.openapi.yaml) y el [contexto del proyecto](docs/PROJECT_CONTEXT.md) para más detalle. El [OpenAPI privado de Analytics](contracts/v1/analytics.openapi.yaml) sigue la implementación FastAPI. La [guía de integración](contracts/v1/analytics.md) define la traducción que usa el worker.

Consulta la [guía del worker y la API pública](docs/CORE_ANALYSIS.md) para analizar materiales desde Postman. Las [operaciones por rol](docs/CORE_OPERATIONS.md) cubren los planes, aprobaciones, compras, inventario y asistente público. Para probar solo Analytics, usa su [guía de Compose y Postman](docs/ANALYTICS_LOCAL_SMOKE.md).

Para detener el entorno y conservar los datos, usa `docker compose down`.
