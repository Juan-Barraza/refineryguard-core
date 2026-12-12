# Importación del Excel del reto

El importador de Core carga un corte de inventario al **30 de noviembre de 2026** y políticas vigentes desde el **1 de diciembre de 2026**. Usa las migraciones [0001](../migrations/0001_core_schema.sql), [0002](../migrations/0002_workbook_model.sql) y [0003](../migrations/0003_workbook_source_values.sql).

## Antes de importar

1. Guarda el Excel localmente, por ejemplo en `data/Hackathon_Datos_Reto_de_Bodegas.xlsx`. Git ignora los archivos Excel.
2. Valida el archivo sin escribir en PostgreSQL. El mapeo incluido corresponde al Excel original del reto y compara las 70 políticas A/B/C.
3. Arranca PostgreSQL. En un volumen nuevo, Compose aplica las tres migraciones en orden. En un volumen existente, comprueba `core.schema_migrations` y aplica solo las que falten, en orden. Estos comandos parten de una base que ya tiene la versión `0001`:

```powershell
Get-Content -Raw migrations/0002_workbook_model.sql | docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
Get-Content -Raw migrations/0003_workbook_source_values.sql | docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
```

## Comandos

```powershell
go run ./cmd/importer -file data/Hackathon_Datos_Reto_de_Bodegas.xlsx -validate-only
go run ./cmd/importer -file data/Hackathon_Datos_Reto_de_Bodegas.xlsx
```

El segundo comando usa `DATABASE_URL` de la sesión de PowerShell. Configúralo con el usuario, contraseña, base y puerto local de PostgreSQL. Los caracteres reservados de la contraseña deben codificarse para una URL. El primer comando funciona sin conexión. `-allow-partial` solo está disponible con `-validate-only` para revisar libros sintéticos pequeños.

## Carga desde la API

Configura `WORKBOOK_IMPORT_TOKEN` en tu `.env` local con un secreto aleatorio de al menos 32 caracteres. La ruta queda deshabilitada si falta ese secreto o la conexión a PostgreSQL. Después incorpora la configuración al contenedor de la API y recrea Nginx para cargar su plantilla:

```powershell
docker compose up -d --build --no-deps api
docker compose up -d --no-deps --force-recreate nginx
```

Desde PowerShell 7, con los puertos de ejemplo:

```powershell
$excel = 'data/Hackathon_Datos_Reto_de_Bodegas.xlsx'
$token = Read-Host 'WORKBOOK_IMPORT_TOKEN de tu .env' -MaskInput
Invoke-RestMethod -Method Post -Uri 'http://localhost:8088/api/v1/imports/workbook' `
  -Headers @{ Authorization = "Bearer $token" } `
  -Form @{ file = (Get-Item -LiteralPath $excel) }
```

Envía solo la parte `file`. Se aceptan libros `.xlsx` de hasta 32 MiB. El resultado es `201 imported` para la primera carga o `200 already_imported` para el mismo archivo. Esta credencial es para la carga administrativa local mientras se implementa la autenticación de usuarios. La CLI y la API comparten las mismas validaciones y el registro de lotes.

## Mapeo de hojas

El [mapeo base](../internal/workbookimport/mapping.json) usa los encabezados del Excel original. La guía del reto fija la fecha de alta de los nuevos en la vigencia de la política, después del corte físico. La cantidad instalada se guarda como nula cuando la hoja la deja vacía para D/E. El lector admite diferencias de tildes, mayúsculas y separadores en los encabezados. Identifica las hojas de datos por nombre y lee los resultados guardados de las fórmulas.

| Hoja | Validación y destino |
| --- | --- |
| Catalogo | 100 materiales. El código se conserva como clave externa y cada registro tiene un UUID. El tipo de código o `es_nuevo` distingue los 90 existentes de los 10 nuevos. Proveedor principal y homologado se guardan por separado. |
| Parametros | 100 filas con el stock físico del corte. Para A/B/C se validan RCA, PP teórico decimal, PP operativo entero, SM, horizonte en años y cantidad sugerida. D/E no requieren política de stock. |
| Historico_mensual | 5.400 filas sin duplicados, con 60 meses entre dic-2021 y nov-2026 para cada existente. Se comprueban las ecuaciones de faltante y stock. Los materiales nuevos se reciben sin historia. |
| Compras | 411 líneas. La clave de línea usa `linea` si existe y, en su ausencia, el material dentro de la OC. Una OC con el mismo material en varias líneas necesita el identificador explícito. Cada línea con recepción genera un registro de recibo. |
| Planes | 143 pares únicos de plan y material. Las filas con un mismo plan deben compartir tipo, fechas y estado. |
| Guia / Diccionario | Referencia para validar y ajustar el formato. Quedan fuera de la carga de datos. |

Usa `-mapping ruta.json` para ajustar nombres de hoja, fila de encabezado o columnas sin cambiar el código. El archivo se combina con el mapeo base. Ejemplo:

```json
{
  "Catalogo": {
    "header_row": 2,
    "columns": {"code": "Código material"}
  }
}
```

## Idempotencia y reconciliación

- El primer import guarda el SHA-256 del archivo, la versión del importador, los conteos y el identificador del lote. Repetir el archivo devuelve `already_imported` y el mismo lote.
- Cada lote usa staging temporal, upsert por clave estable y reconciliación en una sola transacción. Una fila inválida detiene la carga. Un error al escribir o reconciliar revierte el lote completo.
- El stock del corte queda en `inventory_cutoffs` y solo inicializa saldos operativos que aún no existen. El histórico se carga aparte. El tránsito se deriva de las líneas abiertas de compra y se distingue del stock físico.
- Para DATA-02, la referencia usa el consumo de los últimos 36 meses. Calcula el PP teórico y el SM mediante el RCA y el horizonte. La cantidad sugerida se calcula con PP operativo y la posición que resulta del stock físico más las compras abiertas. Los resultados se contrastan con la hoja Parametros.

## Evidencia disponible

Con un libro sintético y PostgreSQL 16 aislado, la primera carga registró 100 materiales, 100 parámetros, 5.400 meses, 411 líneas de compra y 143 filas de plan. El segundo intento devolvió el mismo lote y mantuvo los conteos y el saldo. Una copia con stock final incoherente falló en la validación. Otra carga que chocaba con una orden operativa falló en la reconciliación y revirtió la transacción. Con el Excel original, PostgreSQL 16 devolvió los mismos conteos esperados, 385 recepciones, 26 compras abiertas y 70 políticas A/B/C coincidentes. Repetir el original conservó lote, saldos y materiales. El [contexto del proyecto](PROJECT_CONTEXT.md) registra los casos MAT-005, MAT-018 y MAT-021.
