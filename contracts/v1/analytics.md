# Contrato privado Core ↔ Analytics v1

La referencia para consumir Analytics es [`analytics.openapi.yaml`](analytics.openapi.yaml). Se sincronizó desde el checkout de Analytics identificado en `x-analytics-source`. Los esquemas de entrada y salida se conservan. Core completa la descripción del Bearer obligatorio, los errores y los mensajes de healthcheck para reflejar lo que devuelve FastAPI.

Los ejemplos de [solicitud](fixtures/analytics/request-analysis.json) y [respuesta](fixtures/analytics/response-analysis.json) son los de Analytics y usan datos inventados. Sirven para verificar el contrato, aunque `fixture-snapshot-001` es un identificador de ejemplo. El hash que persistirá Core será SHA‑256 hexadecimal de 64 caracteres.

## Rutas y autenticación

| Ruta | Resultado |
| --- | --- |
| `GET /healthz` | `200`, `{"status":"ok"}`. |
| `GET /readyz` | `200`, `{"status":"ready"}`. El endpoint actual indica que FastAPI responde. |
| `POST /internal/v1/analyze` | Envía un snapshot y devuelve un resultado por material. |
| `POST /internal/v1/assistant` | Envía evidencia autorizada y devuelve una explicación con sus citas. |

Core llama al servicio por la red privada mediante `http://analytics:8001`. En ambos POST envía JSON y `Authorization: Bearer <ANALYTICS_TOKEN>`. El token se configura por entorno. Nginx mantiene las rutas privadas fuera de la API pública y Analytics carece de credenciales de PostgreSQL.

- **401:** token ausente o inválido, con `WWW-Authenticate: Bearer`.
- **422:** validación del esquema o del snapshot. En el asistente, `detail` puede ser una lista de errores o un mensaje de rechazo de evidencia.
- **503:** respuesta explícita del asistente si el proveedor de explicaciones no está disponible. Analytics usa una explicación local al agotar los reintentos por cuota y marca esa respuesta con `LLM_RATE_LIMIT`.

## Decisiones para armar el snapshot

- **Envoltorio.** Enviar `schema_version: "1.0"`, `run_id`, `as_of`, `seed`, `iterations`, `horizon_months`, `mode`, `snapshot_hash` y las listas del snapshot. Para el primer worker, enviar `mode: "operational"`. El servicio actual devuelve ese valor tal como lo recibe y no alterna el algoritmo según él. El backtest seguirá separado.
- **Límites.** Core prepara de 1 a 100 materiales por solicitud. Analytics exige al menos uno y no fija un máximo de materiales en su esquema. Sí valida de 1 a 1000 iteraciones y de 1 a 24 meses de horizonte. El contrato público valida el máximo de 1.000 iteraciones antes de encolar.
- **Material.** Leer `materials.code`, `class`, `family`, `supplier_id`, `is_new`, `installed_quantity`, `nominal_lead_days` y `unit_cost_cop` desde PostgreSQL. Traducir a `material_class`, `family`, `supplier`, `new`, `installed`, `lead_days` y `unit_cost` según el esquema privado. `lead_days` es obligatorio. Si falta el plazo nominal, reportar que el material no se puede enviar. Omitir `installed` para D/E si no aplica y `unit_cost` si no se conoce. Analytics aplica cero a ambos campos omitidos, por lo que un costo omitido debe quedar marcado como faltante para cualquier comparación monetaria. Enviar los importes presentes como cadenas decimales exactas. Para A/B/C, `years` sale de `stock_policies.horizon_years` vigente y debe ser 1 o 2.
- **Stock e histórico.** `stock` es exclusivamente físico. Tomarlo del saldo conocido al corte o del corte histórico correspondiente. Las compras abiertas se envían por separado. Para `history`, enviar demanda solicitada, consumo observado y mes como `YYYY-MM-01`. Analytics admite hasta 120 meses únicos y consecutivos, sin datos posteriores a `as_of`. Un consumo no observado puede ser `null`. Una demanda ausente o una serie con huecos impide incluir ese material en un snapshot válido. Calcular `consumed36` con los 36 meses cerrados de consumo conocido que correspondan al corte. Para códigos nuevos sin historial, enviar cero. Para existentes, detectar consumo incompleto y evitar sustituirlo por cero.
- **Unidades discretas.** Analytics exige enteros JSON para cantidades de entrada. Convertir cantidades como `8.000000` a `8`. Rechazar fracciones o valores fuera de los límites del esquema. Mantener fechas civiles en formato ISO `YYYY-MM-DD`.
- **Órdenes.** Incluir solo líneas de materiales del lote, emitidas al corte. Excluir las canceladas a esa fecha. El saldo abierto es cantidad ordenada menos recepciones conocidas al corte. Para una OC parcialmente recibida, enviar solo el saldo abierto, con `received_on` omitido. Para entrenar plazos, incluir OC/material completamente recibidas al corte, usando la recepción final y la fecha prometida original. Para órdenes abiertas, usar la ETA revisada cuando se conocía al corte y, en su ausencia, la fecha prometida original. Python exige `promised_on` y valida que no sea anterior a la emisión. Si un estado, una recepción o una ETA no pueden reconstruirse para un corte histórico, detectar el dato faltante y evitar usar el valor actual como evidencia histórica.
- **Planes.** Incluir planes conocidos al corte. Omitir los ejecutados a esa fecha. Enviar `cancelled: true` cuando la cancelación ya era conocida. Si hay una OC abierta vinculada de forma inequívoca, enviar su ID privado en `linked_order_id`. Los planes y OC deben referenciar materiales del lote.
- **Identidad y orden.** Agrupar compras por OC y material. Calcular `order_id` y `plan_id` como SHA‑256 de la matriz JSON compacta UTF‑8 `[id_de_Core, code]`, igual que el ejemplo de traducción de Analytics. Ordenar materiales por código, histórico por mes y las listas de compras y planes por sus IDs privados. Para cortar un lote, mantener cada material junto a sus compras y planes. Asignar un `run_id` y un hash propios a cada lote. Los perfiles de proveedor de Analytics se calculan con las recepciones del lote.

## Verificación y traducción de la respuesta

1. Congelar el snapshot. Calcular `snapshot_hash` sobre los bytes UTF-8 de un JSON compacto con orden de campos estable, sin ese campo. Core conserva el JSON consultable en `analysis_jobs.request_payload` y los bytes exactos en `request_wire`. El worker verifica el hash antes de enviar. Analytics devuelve el hash que recibió. Core usa ese eco para correlacionar la respuesta.
2. Exigir coincidencia exacta de `schema_version`, `run_id`, `snapshot_hash`, `as_of`, `seed`, `horizon_months`, `iterations` y `mode`. Leer `seed` como entero para conservar su precisión. Python admite valores de 0 a 2⁶⁴−1. Comprobar que se devuelve un resultado por cada código solicitado, sin duplicados, faltantes ni extras. Descartar la respuesta completa si falla una comprobación.
3. Para reintentos, reutilizar el mismo cuerpo y los mismos identificadores. El diseño de Core prevé 120 s por intento y hasta dos reintentos ante `429`, `5xx` o errores transitorios de transporte. Los errores de validación o de credenciales se corrigen antes de reenviar.
4. Al proyectar a Core, mapear prioridad `HIGH → HIGH`, `MEDIUM → NORMAL`, `LOW → LOW`. La cantidad inmediata sale de `proposal.qty` o es cero si no hay propuesta. Para D/E, conservar `plan_actions` por separado. La simulación privada usa `reference`, `p90` y `optimized` con percentiles. Conservar ese resultado en `analysis_jobs.result_payload` y dejar `Recommendation.simulation` en `null` hasta definir su proyección pública.

## Asistente y evidencia

Enviar `schema_version: "1.0"`, `request_id`, `question` y de 1 a 16 evidencias. Cada evidencia que admite Analytics es plana. Usa los campos y `reason_codes` del esquema privado y conserva `evidence_id` para relacionar la cita. El contexto de la fixture pública de Core usa un formato distinto y necesita traducción antes de enviarse.

Marca la evidencia derivada del Excel del reto como `source: "challenge"`. Analytics usa la explicación local por defecto. Cuando se habilita `LLM_ALLOW_CHALLENGE=1` junto a `LLM_ENABLED=1`, puede explicar esa evidencia con Gemini. `X-Assistant-Provider` informa el origen de la respuesta. Core aplica sus permisos antes de construir la evidencia y comprueba que el `request_id` y las citas de la salida correspondan a lo enviado.

## Sincronización

Desde Core, con el checkout vecino de Analytics y PyYAML:

```sh
python scripts/sync_analytics_contract.py ../refineryguard-analytics
python scripts/sync_analytics_contract.py ../refineryguard-analytics --check
```

El script actualiza el OpenAPI privado y los dos ejemplos de análisis de Core. El script de aceptación comprueba el adaptador Go y el worker por Compose. [Guía de análisis](../../docs/CORE_ANALYSIS.md)
