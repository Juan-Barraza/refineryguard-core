# Contratos de integración v1

Este directorio es la fuente de verdad de los DTO compartidos. Dev 1 mantiene los contratos; Dev 2/3 revisan `analytics.md` y Dev 4 revisa `core.openapi.yaml` antes de generar clientes o fijar una versión de consumo.

## Archivos

- `core.openapi.yaml`: API pública de Core para Web, bajo `/api/v1`.
- [`analytics.md`](analytics.md) documenta la versión provisional de la API privada en `/internal/v1` con los ejemplos aportados por Analytics.
- `fixtures/`: incluye una página de 100 materiales, casos MAT-005 y MAT-021, recomendaciones, asistente y errores públicos para generar clientes y validar compatibilidad.

## Estado y reglas

- Versión de esquema actual: `1.0`; cambios compatibles se agregan dentro de v1. Cambios incompatibles requieren v2.
- Estas especificaciones describen el contrato previsto; no implican que todas las rutas estén implementadas en el scaffold.
- Antes del tag `contracts-v1.0.0`, Dev 2/3 y Dev 4 deben revisar sus contratos consumidores. Los repos consumidores deben fijar el mismo tag/commit; no copiar ni editar DTO generados.
- Core es la autoridad de datos, permisos, estados y trazabilidad. Analytics no recibe acceso a PostgreSQL ni ejecuta cambios. Web solo llama a Core.
- En la API pública, los valores monetarios se expresan en pesos colombianos enteros. Las cantidades usan la unidad del material. Las fechas civiles usan `YYYY-MM-DD` y los timestamps, RFC 3339 UTC. En la API de Analytics, los importes del payload se envían como cadenas.
- Core conserva su contrato público. La traducción al formato de Analytics, incluido el modo `operational` del ejemplo y el máximo de 1000 iteraciones, queda para la integración.
- Todas las fixtures están identificadas como sintéticas. No reemplazan ni afirman importar `Hackathon_Datos_Reto_de_Bodegas.xlsx`.

## Seguridad y datos

- Web usa sesión same-origin en cookie HttpOnly/Secure/SameSite; mutaciones incluyen `X-CSRF-Token`. Las escrituras idempotentes incluyen `Idempotency-Key`.
- Core valida identidad, rol, permiso, versión del recurso y transición antes de mutar.
- Core autentica llamadas privadas a Analytics con token de servicio inyectado; el endpoint privado no se publica en Nginx ni en puertos del host.
- El asistente recibe solo contexto autorizado por Core, cita `evidence_id` y no ejecuta acciones.

## Validación local

Desde la raíz del repo:

```powershell
python -m json.tool contracts/v1/fixtures/materials.json
python -m json.tool contracts/v1/fixtures/recommendations.json
```

La validación formal OpenAPI y las pruebas contractuales se agregarán al CI en la fase de integración. No se versionan respuestas reales ni datos del Excel en estos fixtures.
