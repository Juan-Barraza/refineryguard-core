# Primer flujo HTTP de Core

## Preparar PostgreSQL y las cuentas

Aplica las migraciones hasta `0007`. Si tu volumen ya tiene `0003` y todavía falta la migración de sesiones, aplica `0004` primero.

```powershell
Get-Content -Raw migrations/0004_core_sessions.sql | docker compose exec -T postgres sh -c 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'
```

Core toma la conexión de Compose. Para el comando de provisión ejecutado desde el host, define `DATABASE_URL` en PowerShell con tu conexión local. Usa la misma conexión que usaste para el importador CLI. Crea las cuentas de demo una vez, con contraseñas distintas de al menos 12 caracteres. El ejemplo crea Bodega y ADIN. Para los ocho roles y una conexión automática usa `pwsh -NoProfile -File scripts/setup-local.ps1` desde la raíz del repositorio.

```powershell
foreach ($account in @(
    @{ Username='bodega'; Display='Bodega'; Role='WAREHOUSE' }
    @{ Username='adin'; Display='ADIN'; Role='ADIN' }
)) {
    $secret = Read-Host "Contraseña de $($account.Username)" -AsSecureString
    try {
        $env:AUTH_DEMO_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
        go run ./cmd/provision-user -username $account.Username -name $account.Display -role $account.Role
        if ($LASTEXITCODE -ne 0) { throw 'No se pudo crear la cuenta.' }
    } finally {
        Remove-Item Env:AUTH_DEMO_PASSWORD -ErrorAction SilentlyContinue
    }
}
```

El correo es opcional. Deja `AUTH_EMAIL_LOOKUP_KEY=` vacío para iniciar sesión por usuario. Si Core recibe una clave inválida, desactiva la búsqueda por correo y mantiene disponible el acceso por usuario. Si habilitas el correo, configura una clave estable `AUTH_EMAIL_LOOKUP_KEY` de al menos 32 bytes aleatorios en Base64 en Core y en la sesión que ejecuta la provisión. Agrega `-email` al crear la cuenta. PostgreSQL guarda el índice HMAC del correo, no la dirección. Las contraseñas se verifican con Argon2id.

Reconstruye la API y recrea Nginx con PostgreSQL en ejecución:

```powershell
docker compose up -d --build api
docker compose up -d --no-deps --force-recreate nginx
```

Compose usa `AUTH_COOKIE_SECURE=false` para la demo por HTTP local. Activa `AUTH_COOKIE_SECURE=true` cuando sirvas Core por HTTPS. No uses las credenciales de demo fuera del entorno de desarrollo.

Aplica las migraciones pendientes hasta `0007` siguiendo la [guía de análisis](CORE_ANALYSIS.md#arranque-y-actualización).

## Prueba con Postman

Usa `http://localhost:8088` con los puertos de ejemplo. Conserva las cookies entre solicitudes y usa el mismo host durante todo el flujo.

| Método y ruta | Entrada | Resultado |
| --- | --- | --- |
| `GET /readyz` | Sin sesión | `200` cuando PostgreSQL y las migraciones hasta `0007` están listos. `503` si una comprobación falla. |
| `POST /api/v1/login` | JSON con `identifier` y `password` | `200`, perfil, `csrf_token` y cookie `rg_session`. `401` para credenciales inválidas. |
| `GET /api/v1/me` | Cookie de sesión | `200` con identidad, rol, permisos y token CSRF. |
| `GET /api/v1/materials?page=1&page_size=25&class=B` | Cookie con permiso de lectura | `200` con los materiales filtrados. El parámetro opcional `q` busca por código o descripción. |
| `GET /api/v1/materials/MAT-021` | Cookie con permiso de lectura | Con el Excel importado: stock físico 0, tránsito 3 y posición 3. Incluye historial, proveedor, órdenes abiertas y planes del material. |
| `POST /api/v1/logout` | Cookie y header `X-CSRF-Token` con el valor de `/me` | `204`. Repetir `GET /api/v1/me` devuelve `401`. |

Core revalida la cuenta, su rol y sus permisos en cada petición protegida. Bodega y ADIN tienen lectura de materiales. La migración `0005` agrega el permiso de simulación a ADIN. La migración `0006` habilita el ciclo de aprobación por rol. El token administrativo de carga sigue siendo independiente.

Cada cuenta tiene hasta cinco intentos por cada ventana de cinco minutos. Core también limita por IP del socket y Nginx limita por IP del cliente. Los intentos limitados devuelven `429`. La sesión vence a las ocho horas y se revoca al salir. Core guarda el hash del identificador de sesión.
