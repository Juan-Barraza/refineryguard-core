# Prueba local de Analytics con Compose y Postman

Core ya sirve salud, readiness, sesiones, perfil, materiales e importación. La [especificación pública](../contracts/v1/core.openapi.yaml) también documenta rutas pendientes de implementación. La prueba de esta guía levanta solo Analytics.

## Levantar Analytics para Postman

Desde la raíz de Core, configura `ANALYTICS_TOKEN` en el `.env` de Core. Las variables y los valores de ejemplo están en [el archivo de entorno de Core](../.env.example). Usa estos comandos para levantar Analytics desde el Compose principal.

```powershell
docker compose config --quiet
docker compose up -d --build --wait analytics
docker compose ps analytics
```

En Postman, importa la [colección de pruebas](postman/analytics-smoke.postman_collection.json). Crea un entorno con `analytics_base_url=http://127.0.0.1:8001` y asigna el valor de `ANALYTICS_TOKEN` a la variable local `analytics_token`. Ejecuta **Run collection**. Si cambias `ANALYTICS_PORT` en Core, actualiza también la URL en Postman.

- **Salud y readiness** devuelven `200`.
- **Analyze** prueba el rechazo sin token, el límite de 1.000 iteraciones y la correlación de los ocho campos del snapshot. Cubre D/E sin pronóstico ni propuesta y valida el pronóstico y la política de referencia de un código nuevo.
- **Assistant** comprueba el rechazo de un token incorrecto, el ID de solicitud, las citas devueltas y el rechazo de evidencia duplicada.

El puerto local escucha en `127.0.0.1`. Desde la red de Compose, el servicio está disponible en `http://analytics:8001`. El proveedor LLM queda desactivado por defecto.

Para detener solo Analytics, usa `docker compose stop analytics`.

## Al integrar el worker y el asistente

El worker usa `ANALYTICS_URL=http://analytics:8001` y el mismo `ANALYTICS_TOKEN` que Analytics. Las pruebas de la API pública entran por Nginx. [Guía de análisis](CORE_ANALYSIS.md)

Para probar el proveedor real, pon `ANALYTICS_LLM_ENABLED=1` en el `.env` de Core y vuelve a ejecutar `docker compose up -d analytics`. Compose lee por defecto las credenciales y el modelo desde `../refineryguard-analytics/.env`. Configura `LLM_BASE_URL=https://generativelanguage.googleapis.com/v1beta` para el cliente nativo `generateContent`. Usa evidencia inventada marcada como `demo` o `invented`. Con `ANALYTICS_LLM_ENABLED=1` el chat público también usa Gemini para la evidencia del reto. Para mantener esa evidencia en modo local, configura `ANALYTICS_LLM_ALLOW_CHALLENGE=0`. Analytics envía al proveedor un tema y hechos numéricos con alias. El chat público devuelve `provider` y la API privada indica el origen en `X-Assistant-Provider`. El análisis de inventario funciona con el proveedor desactivado.

Para probar Core → Analytics → Gemini por Nginx, ejecuta `pwsh -NoProfile -File scripts/test_analysis_compose.ps1 -LiveAssistant`. Usa un PostgreSQL temporal con datos inventados y requiere la configuración del proveedor de Analytics.

### Pruebas de aceptación de Core

En Postman, usa el host de Nginx. La cookie del login acompaña las consultas. Envía `X-CSRF-Token` y `Idempotency-Key` en las mutaciones que los requieran según el OpenAPI público.

| Criterio | Prueba | Resultado esperado |
| --- | --- | --- |
| INT-01 | Enviar `POST /api/v1/analyses` y consultar `GET /api/v1/jobs/{id}`. Repetir con el mock y con Python cambiando `ANALYTICS_URL`. | `202`, luego `SUCCEEDED`, con los campos de correlación y códigos validados por Core. Un payload inválido devuelve `422`. |
| INT-02 | Configurar el mock para devolver `503` o superar el timeout. Probar también un `422`. | Hasta dos reintentos ante fallos transitorios. `FAILED` al agotarse. El `422` no se reintenta. Confirmar por lectura de la DB que no se duplican recomendaciones. |
| WF-01 | Intentar aprobar como Bodega, luego como ADIN sin validación técnica cuando aplica y después con stock cambiado. | `403`, `409` y `409` con recomendación `STALE`, respectivamente. Verificar el registro de auditoría. |
| SEC-01 | Consultar sin sesión, mutar con CSRF inválido y acceder a `/internal/v1/analyze` por Nginx. | `401`, `403` y `404`. Probar también expiración de la sesión para la demo. |
| OPS-01 | Reiniciar el worker con un job reclamado y lanzar dos consumos concurrentes sobre stock de una unidad. | El job se recupera tras vencer el lease. Solo un consumo se confirma. |

La demo mantiene las sesiones de Core en PostgreSQL. Las comprobaciones de Keycloak y OIDC corresponden al futuro despliegue que los adopte.
