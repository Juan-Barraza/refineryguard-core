# Operaciones de Core por rol

Usa Swagger en `http://localhost:8088/docs/` o importa la [colección de Postman](postman/core-api.postman_collection.json). El navegador y Postman usan Core por Nginx. En Postman, conserva la cookie y actualiza el `csrf_token` al cambiar de cuenta. Para las pruebas manuales usa la carpeta **Operaciones por rol**. La carpeta **API de Core** prueba el recorrido base con ADIN.

## Actualizar una base existente

Ejecuta solo los archivos pendientes hasta `0007` en orden. Si ya tienes `0006`, omite la primera línea. En un volumen nuevo PostgreSQL aplica todas las migraciones al iniciar.

```powershell
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0006_operational_api.sql'
docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -f /docker-entrypoint-initdb.d/0007_workflow.sql'
docker compose up -d --build
```

Puedes crear cuentas con `go run ./cmd/provision-user` usando la conexión y el procedimiento de la [guía de sesiones](CORE_SESSION.md). Usa cuentas distintas para ENGINEERING, ADIN y MANAGER. La cuenta de Bodega usa WAREHOUSE.

## Probar las dos rutas de análisis

1. Inicia sesión como ADIN con `POST http://localhost:8088/api/v1/login` y cuerpo `{"identifier":"adin","password":"<tu contraseña>"}`. Deja que Postman conserve la cookie `rg_session`.
2. Envía `POST http://localhost:8088/api/v1/analyses` con `Content-Type: application/json`, `X-CSRF-Token` de la respuesta del login e `Idempotency-Key: analisis-postman-001`.

   ```json
   {"material_codes":["MAT-018"],"horizon_months":12,"iterations":50,"seed":42,"mode":"OPERATING"}
   ```

3. Espera `202 QUEUED` y copia `Location`. Envía `GET http://localhost:8088/api/v1/jobs/{job_id}` con la misma sesión. Repite hasta `SUCCEEDED` o `FAILED`. En `SUCCEEDED`, `result` trae las recomendaciones disponibles. En `FAILED`, `error` indica la causa.
4. Reenvía el POST con la misma clave y el mismo cuerpo para comprobar que devuelve el mismo `job_id`. Cambia la semilla con esa misma clave para comprobar el `409`.

## Aprobaciones y ciclo de una compra

| Orden | Rol | Solicitud y resultado |
| --- | --- | --- |
| 1 | ENGINEERING | `POST /recommendations/{id}/validate` con motivo y `expected_version` cuando se requiere revisión técnica. Devuelve `TECH_VALIDATED`. |
| 2 | ADIN | `POST /recommendations/{id}/approve` con motivo y versión. Devuelve `ADIN_APPROVED`. Si faltó la validación técnica exigida, devuelve `409`. |
| 3 | MANAGER | Para una compra, llama a la misma ruta de aprobación con `approved_unit_cost_cop` y la versión actual. Devuelve `BUDGET_APPROVED`. El monto es el precio unitario máximo. |
| 4 | PROCUREMENT | `POST /purchase-orders`, una línea por recomendación aprobada. Envía su `recommendation_id`, la cantidad aprobada y un precio unitario dentro del tope. |
| 5 | PROCUREMENT | `POST /purchase-orders/{id}/events` con `PROMISE_REVISED` o `DELAY_REPORTED`. Usa la versión actual de la orden. |
| 6 | WAREHOUSE | Usa la ruta de eventos con `RECEIPT_RECORDED` y `line_receipts`. El inventario aumenta por la cantidad recibida. Una recepción completa cierra la tarea de retraso. |

Las rutas de la tabla llevan el prefijo `/api/v1`. El botón **Rechazar** de la colección usa una recomendación separada. El rol puede rechazar durante su etapa y debe indicar el motivo. Una recomendación de un análisis anterior a `0006` requiere repetir el análisis antes de aprobar, porque la versión anterior de Core no guardaba la referencia usada para verificar stock y política. Si cambia el stock o la política después del snapshot, Core guarda `STALE` y devuelve `409` al aprobar.

## Planes, stock y asistente

- Como MAINTENANCE, crea por `POST /api/v1/plans` y actualiza por `PATCH /api/v1/plans/{id}`. El body de actualización requiere `expected_version`. Cancelar libera las reservas activas.
- Como WAREHOUSE, registra consumos, ajustes u otras recepciones por `POST /api/v1/inventory/movements`. La operación usa la bodega `MAIN`. Si se trata de una orden, usa su evento de recepción. El saldo se verifica dentro de la transacción.
- `POST /api/v1/assistant/chat` recibe una pregunta y referencias de materiales. Core reconstruye los hechos desde PostgreSQL y devuelve las citas. La respuesta indica `provider: "gemini"` al generar con Gemini o `provider: "local"` al explicar localmente. `ANALYTICS_LLM_ENABLED=1` activa Gemini en Compose y `ANALYTICS_LLM_ALLOW_CHALLENGE=0` conserva el modo local para el reto.

Para creaciones, eventos y movimientos indica una `Idempotency-Key` de 8 a 128 caracteres. Repite la clave y el cuerpo exacto para obtener la respuesta original. Para una acción nueva, usa una clave nueva. En actualizaciones y aprobaciones conserva la versión que devuelve la API.

Para el smoke completo en un proyecto aislado, ejecuta `pwsh -NoProfile -File scripts/test_analysis_compose.ps1`.
