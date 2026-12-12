#Requires -Version 7
[CmdletBinding()]
param([string]$WorkbookPath, [switch]$SkipUsers)

$ErrorActionPreference = 'Stop'
$originalURL = $env:DATABASE_URL
$originalPassword = $env:AUTH_DEMO_PASSWORD
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $config = docker compose config --format json | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'No se pudo leer compose.yaml.' }
    $postgres = $config.services.postgres
    $db = $postgres.environment
    $port = ($postgres.ports | Where-Object target -eq 5432 | Select-Object -First 1).published
    if (!$port) { throw 'Falta el puerto local de PostgreSQL.' }
    $user = [uri]::EscapeDataString($db.POSTGRES_USER)
    $password = [uri]::EscapeDataString($db.POSTGRES_PASSWORD)
    $name = [uri]::EscapeDataString($db.POSTGRES_DB)
    $env:DATABASE_URL = "postgresql://${user}:${password}@127.0.0.1:${port}/${name}?sslmode=disable"
    Remove-Variable config, postgres, password
    function Invoke-LocalQuery([string]$Query) {
        $rows = docker compose exec -T postgres psql -XAtq -U $db.POSTGRES_USER -d $db.POSTGRES_DB -v ON_ERROR_STOP=1 -c $Query
        if ($LASTEXITCODE -ne 0) { throw 'Revisa PostgreSQL y las migraciones del README.' }
        return $rows
    }
    if ((Invoke-LocalQuery "SELECT count(*) FROM core.schema_migrations WHERE version='0007'") -ne '1') {
        throw 'Falta la migración 0007. Sigue el README antes de crear usuarios.'
    }
    if (!$SkipUsers) {
        $accounts = [ordered]@{
            bodega='WAREHOUSE'
            adin='ADIN'
            ingenieria='ENGINEERING'
            compras='PROCUREMENT'
            mantenimiento='MAINTENANCE'
            gerente='MANAGER'
            auditor='AUDITOR'
            admin='ADMIN'
        }
        $existing = @(Invoke-LocalQuery @'
SELECT lower(u.username) || '|' || coalesce(r.code,'') || '|' || u.active::text
FROM core.users u LEFT JOIN core.user_roles ur ON ur.user_id=u.id
LEFT JOIN core.roles r ON r.id=ur.role_id
'@)
        foreach ($account in $accounts.GetEnumerator()) {
            $login = $account.Key
            $role = $account.Value
            $matchesForUser = @($existing | Where-Object { $_.StartsWith("$login|") })
            if ($matchesForUser.Count -gt 0) {
                if ($matchesForUser.Count -ne 1 -or $matchesForUser[0] -ne "$login|$role|true") {
                    throw "Revisa $login. La cuenta existente está inactiva o sus roles difieren de $role. No se modificó."
                }
                Write-Host "$login ($role) ya existe. Conserva su contraseña."
                continue
            }
            $secret = Read-Host "Contraseña de $login ($role), mínimo 12 bytes" -AsSecureString
            try {
                $env:AUTH_DEMO_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
                go run ./cmd/provision-user -username $login -name $role -role $role
                if ($LASTEXITCODE -ne 0) { throw "No se pudo crear $login. Corrige el error y repite el comando." }
            } finally {
                $secret.Dispose()
                $env:AUTH_DEMO_PASSWORD = $originalPassword
            }
        }
        Invoke-LocalQuery @'
SELECT r.code, string_agg(p.code, ', ' ORDER BY p.code)
FROM core.roles r JOIN core.role_permissions rp ON rp.role_id=r.id
JOIN core.permissions p ON p.id=rp.permission_id GROUP BY r.code ORDER BY r.code
'@
    }
    if ($WorkbookPath) {
        $file = (Resolve-Path -LiteralPath $WorkbookPath).Path
        go run ./cmd/importer -file $file -validate-only
        if ($LASTEXITCODE -ne 0) { throw 'Falló la validación del Excel.' }
        go run ./cmd/importer -file $file
        if ($LASTEXITCODE -ne 0) { throw 'Falló la importación del Excel.' }
    }
} finally {
    $env:DATABASE_URL = $originalURL
    $env:AUTH_DEMO_PASSWORD = $originalPassword
    Pop-Location
}
