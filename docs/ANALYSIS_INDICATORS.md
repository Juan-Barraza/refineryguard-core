# Indicadores de Analytics en Core

1. Crea un análisis con `POST /api/v1/analyses`.
2. Consulta `GET /api/v1/jobs/{job_id}` con la misma sesión.
3. Cuando el estado sea `SUCCEEDED`, lee `as_of` e `indicators`. El campo `result` conserva las recomendaciones y su flujo de aprobación.

Cada entrada de `indicators` corresponde a un material evaluado, incluso cuando no generó recomendación. Antes de que el análisis termine con éxito, `indicators` es `null`. Un pronóstico, riesgo o simulación individual también puede ser `null` si Analytics no pudo calcularlo.

| Campo | Uso |
| --- | --- |
| `forecast.monthly_mean` | Demanda media mensual en unidades. `method`, `mae` y `state` describen el método y la calidad disponible. |
| `risk.p` | Probabilidad de quiebre entre 0 y 1. Consulta `horizon_months`, `first_window` y `warnings` para interpretarla. |
| `simulation` | Escenarios `reference`, `p90` y `optimized` con sus políticas y percentiles p10, p50 y p90. `inventory_value` y `cost` están en COP según el horizonte de la simulación. |

En `GET /api/v1/materials/{code}`, `analysis` incluye los indicadores del último análisis exitoso de ese material que hizo la cuenta actual. Devuelve `job_id` y `as_of` para identificar el corte. El campo `forecast` también refleja ese pronóstico. Si la cuenta carece de `policy:simulate` o de un análisis para el material, ambos campos son `null`.

Core lee el resultado guardado por el worker y proyecta campos explícitos para la API. La migración `0008` habilita la proyección de resultados históricos. Las métricas reflejan el corte analizado y pueden diferir del inventario actual. El contrato de la colección de recomendaciones conserva su campo previo de simulación. Para los tres escenarios completos usa `indicators` o `analysis`.

[Contrato OpenAPI](../contracts/v1/core.openapi.yaml)


## Integración en Frontend

- Tras el `202` de `POST /analyses`, conserva el `job_id` y consulta el job cada 2 segundos con la cookie de la misma sesión. Detén la consulta en `SUCCEEDED`, `FAILED` o al salir de la vista. En `FAILED`, muestra `error.message`. Un `404` también puede indicar que el job pertenece a otra cuenta.
- Ordena las filas por `material_code`. Para cruzar recomendaciones e indicadores usa ese campo en ambos arreglos. Muestra indicadores aunque `result` esté vacío. Usa la simulación de `indicators` para esta pantalla y la de `analysis` en el detalle de materiales.
- Muestra el corte `as_of`. En `first_window`, 1 es el primer mes proyectado con quiebre en al menos un escenario. La probabilidad `p` se muestra como porcentaje. Para métricas faltantes muestra «Sin datos». Conserva el cero cuando sea un resultado válido.
- Compara `reference`, `p90` y `optimized` con sus medianas y rangos p10–p90. El nombre del escenario `p90` es independiente del percentil que se elija para ver cada métrica. Si `feasible=false`, muestra «No se encontró una política que cumpla la meta de servicio».
- Renderiza `result` como recomendaciones con identidad y estado propios. Una recomendación `PROPOSED` sigue pendiente de aprobación.

### Ejemplo de aceptación con MAT-018

En el job validado en local y con corte al 1 de diciembre de 2026, la pantalla debe mostrar demanda media de **0,42 unidades/mes**, riesgo simulado de **100 % en 12 meses** y primer quiebre desde el **mes 1**. Debe indicar que falta un perfil de plazos (`NO_LEAD_PROFILE`). En la comparación de políticas, el escenario de referencia tiene servicio mediano de **62,5 %** y costo mediano de **103.327.000 COP**. Los tres escenarios devueltos coinciden y `feasible` es falso. En recomendaciones debe aparecer **Comprar 5 unidades**, en estado propuesto y con validación técnica requerida.
