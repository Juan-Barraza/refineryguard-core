# Contratos de integración v1

Este directorio es la fuente de verdad de los DTO compartidos. Dev 1 mantiene los contratos. Antes de generar clientes o fijar una versión, Dev 2/3 revisan el contrato privado y Dev 4 revisa `core.openapi.yaml`.

## Archivos

- `core.openapi.yaml`: API pública de Core para Web, bajo `/api/v1`.
- [`analytics.md`](analytics.md) documenta cómo construir el snapshot y traducir la respuesta privada a Core.
- [OpenAPI privado](analytics.openapi.yaml) describe las rutas implementadas por Analytics. [Los ejemplos de análisis](fixtures/analytics/) vienen del mismo checkout.
- `fixtures/`: incluye una página de 100 materiales, casos MAT-005 y MAT-021, recomendaciones, asistente y errores públicos para generar clientes y validar compatibilidad.

## Estado y reglas

- Versión de esquema actual: `1.0`; cambios compatibles se agregan dentro de v1. Cambios incompatibles requieren v2.
- El estado de las rutas públicas se indica en el OpenAPI de Core. El contrato privado sigue la versión de Analytics fijada en el OpenAPI.
- Antes del tag `contracts-v1.0.0`, Dev 2/3 y Dev 4 deben revisar sus contratos consumidores. Los repos consumidores deben fijar el mismo tag/commit; no copiar ni editar DTO generados.
- Core es la autoridad de datos, permisos, estados y trazabilidad. Analytics no recibe acceso a PostgreSQL ni ejecuta cambios. Web solo llama a Core.
- Los importes se expresan en COP. El snapshot privado usa cadenas decimales para los importes y enteros para las cantidades. Las fechas civiles usan `YYYY-MM-DD` y los timestamps, RFC 3339 UTC.
- Core adapta `OPERATING` al modo privado `operational` y valida el máximo de 1.000 iteraciones al encolar.
- Todas las fixtures están identificadas como sintéticas. No reemplazan ni afirman importar `Hackathon_Datos_Reto_de_Bodegas.xlsx`.

## Seguridad y datos

- Web usa sesión same-origin en cookie HttpOnly/Secure/SameSite; mutaciones incluyen `X-CSRF-Token`. Las escrituras idempotentes incluyen `Idempotency-Key`.
- Core valida identidad, rol, permiso, versión del recurso y transición antes de mutar.
- Core autentica llamadas privadas a Analytics con un token de servicio. En Compose local se puede probar por loopback. Nginx bloquea `/internal/`.
- El asistente recibe solo contexto autorizado por Core, cita `evidence_id` y no ejecuta acciones.

## Validación local

Desde la raíz del repo:

```powershell
python -m json.tool contracts/v1/fixtures/materials.json
python -m json.tool contracts/v1/fixtures/recommendations.json
```

La [guía privada](analytics.md#sincronización) incluye el comando para verificar que la especificación y los ejemplos coinciden con el checkout de Analytics. Los ejemplos usan datos sintéticos.
