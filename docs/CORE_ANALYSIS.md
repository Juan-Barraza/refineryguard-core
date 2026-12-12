# Análisis de inventario desde Core

El worker toma el snapshot de PostgreSQL que quedó guardado al encolar. El servicio principal y el worker arrancan desde el mismo `compose.yaml`. Analytics se resuelve como `http://analytics:8001` en la red de Compose.

## Arranque y actualización

Con un volumen nuevo, PostgreSQL ejecuta las migraciones de arranque. Con un volumen existente aplica las migraciones que falten hasta `0007`, en orden.

```powershell
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0005_analysis_worker.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0006_operational_api.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0007_workflow.sql'
docker compose up -d --build
docker compose ps
```

Core y Analytics comparten el `ANALYTICS_TOKEN` configurado en el `.env` de Core. El worker usa un timeout de 120 segundos por defecto. Ante `429`, `5xx` y fallos transitorios de transporte hace hasta dos reintentos con backoff. Una respuesta `4xx` de validación o un resultado incompatible terminan el job. El historial del Excel puede validarse siguiendo la [guía de importación](WORKBOOK_IMPORT.md).

## Postman y Frontend

Importa la [colección Core API](postman/core-api.postman_collection.json). En un entorno local de Postman asigna `base_url` (por defecto `http://localhost:8088`), `identifier`, `password` y `material_code` (por defecto `MAT-018`). Usa una cuenta ADIN para ejecutar la carpeta **API de Core**. La cuenta Bodega puede leer el inventario. La carpeta **Importación manual** requiere seleccionar el Excel en el campo `file` y asignar `workbook_import_token` localmente.

En Frontend, llama a la misma URL de Nginx para conservar la cookie de sesión. Al iniciar sesión, recoge el `csrf_token` del perfil. Para analizar envía `POST /api/v1/analyses` con `X-CSRF-Token` y una `Idempotency-Key` nueva por intención.

```json
{
  "material_codes": ["MAT-018"],
  "horizon_months": 12,
  "iterations": 50,
  "seed": 42,
  "mode": "OPERATING"
}
```

El `202` trae `job_id` y `Location`. Consulta esa URL hasta `SUCCEEDED` o `FAILED`. Repetir la misma clave y solicitud devuelve el mismo job. El mismo usuario con un cuerpo distinto obtiene `409`. La consulta del estado está limitada al usuario que creó el job. Si el snapshot tiene datos incompatibles o el request supera 1.000 iteraciones, Core responde `422`. El resultado público contiene las recomendaciones disponibles. Los resultados privados de Analytics se guardan completos en PostgreSQL.

Swagger documenta las lecturas y escrituras habilitadas, incluidos el asistente y las [operaciones por rol](CORE_OPERATIONS.md). [Contrato público](../contracts/v1/core.openapi.yaml)

## Pruebas de aceptación

Desde Core, ejecuta el script con PowerShell 7. Levanta un proyecto Compose aislado y elimina su propio volumen temporal al terminar. Verifica Analytics real y un mock cambiando `ANALYTICS_URL`. Comprueba la correlación, la idempotencia, los fallos `503` y timeout, la validación `422`, la recuperación tras un error transitorio y el reclamo tras vencer el lease.

```powershell
pwsh -NoProfile -File scripts/test_analysis_compose.ps1
```

Puedes agregar `-WorkbookPath` para cargar y repetir la ingesta del Excel original y analizar MAT-005, MAT-018 y MAT-021. Con `-NewmanPath` apuntando al ejecutable JavaScript de Newman, el mismo script ejecuta por Nginx las aserciones de la colección pública.
