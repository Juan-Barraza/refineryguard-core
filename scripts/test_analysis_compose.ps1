#Requires -Version 7
[CmdletBinding()]
param([int]$DbPort = 15439, [int]$CorePort = 18084, [int]$GatewayPort = 18089, [int]$AnalyticsPort = 18085,
      [string]$WorkbookPath, [string]$NewmanPath, [switch]$LiveAssistant)

$ErrorActionPreference = 'Stop'
$stamp = [Guid]::NewGuid().ToString('N').Substring(0, 8)
$project = "rg-analysis-$stamp"
$mock = "$project-mock"
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$testEnvironment = @{
    COMPOSE_PROJECT_NAME = $project
    POSTGRES_CONTAINER_NAME = "$project-postgres"
    API_CONTAINER_NAME = "$project-api"
    DB_USER = 'rg_test'
    DB_PASSWORD = [Guid]::NewGuid().ToString('N')
    DB_NAME = 'rg_test'
    DB_HOST = 'postgres'
    DB_PORT = "$DbPort"
    DB_SSLMODE = 'disable'
    APP_PORT = "$CorePort"
    NGINX_PORT = "$GatewayPort"
    AUTH_COOKIE_SECURE = 'false'
    AUTH_EMAIL_LOOKUP_KEY = ''
    WORKBOOK_IMPORT_TOKEN = [Guid]::NewGuid().ToString('N')
    ANALYTICS_TOKEN = [Guid]::NewGuid().ToString('N')
    ANALYTICS_PORT = "$AnalyticsPort"
    ANALYTICS_ENV_FILE = './.cache/analysis-test-no-secrets.env'
    ANALYTICS_LLM_ENABLED = '0'
    ANALYTICS_LLM_ALLOW_CHALLENGE = '0'
    ANALYTICS_URL = 'http://analytics:8001'
    ANALYTICS_TIMEOUT = '120s'
    ANALYTICS_RETRY_BACKOFF = '150ms'
    AUTH_DEMO_PASSWORD = [Guid]::NewGuid().ToString('N')
}
if ($LiveAssistant) {
    $testEnvironment.ANALYTICS_ENV_FILE = (Resolve-Path (Join-Path $root '../refineryguard-analytics/.env')).Path
    $testEnvironment.ANALYTICS_LLM_ENABLED = '1'
    $testEnvironment.ANALYTICS_LLM_ALLOW_CHALLENGE = '1'
}
$testEnvironment.DATABASE_URL = "postgresql://rg_test:$($testEnvironment.DB_PASSWORD)@127.0.0.1:$DbPort/rg_test?sslmode=disable"
$previous = @{}

function Compose {
    docker compose -p $project @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker Compose falló.' }
}
function Assert($condition, $message) {
    if (-not $condition) { throw $message }
}
function DB([string]$sql) {
    $result = Compose exec -T postgres psql -XqAt -v ON_ERROR_STOP=1 -U rg_test -d rg_test -c $sql
    return "$result".Trim()
}
function Call([string]$method, [string]$path, $body, $session, $headers = @{}) {
    $request = @{
        Uri = "http://127.0.0.1:$GatewayPort$path"
        Method = $method
        WebSession = $session
        Headers = $headers
        SkipHttpErrorCheck = $true
        TimeoutSec = 12
    }
    if ($null -ne $body) {
        $request.ContentType = 'application/json'
        $request.Body = ConvertTo-Json -InputObject $body -Depth 12 -Compress
    }
    $response = Invoke-WebRequest @request
    return @{ Status = [int]$response.StatusCode; Data = ($response.Content | ConvertFrom-Json); Headers = $response.Headers }
}
function StartJob([int]$seed, [string]$key, $session, [string]$csrf, [int]$iterations = 50) {
    $body = @{ material_codes = @('PART-NEW'); horizon_months = 12; iterations = $iterations; seed = $seed }
    return Call POST '/api/v1/analyses' $body $session @{'X-CSRF-Token'=$csrf;'Idempotency-Key'=$key}
}
function WaitJob($id, $session) {
    $until = [DateTime]::UtcNow.AddSeconds(35)
    do {
        $reply = Call GET "/api/v1/jobs/$id" $null $session
        Assert ($reply.Status -eq 200) 'GET job no devolvió 200.'
        if ($reply.Data.status -in @('SUCCEEDED','FAILED')) { return $reply.Data }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $until)
    throw "El job $id no llegó a estado terminal."
}

Push-Location $root
try {
    foreach ($name in $testEnvironment.Keys) {
        $previous[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name, $testEnvironment[$name])
    }
    Compose config --quiet
    Compose up -d --build --wait --wait-timeout 100 postgres api analytics nginx worker
    $deadline = [DateTime]::UtcNow.AddSeconds(30)
    do {
        try {
            $ready = Invoke-RestMethod "http://127.0.0.1:$GatewayPort/readyz" -TimeoutSec 2
        } catch {
            $ready = $null
            Start-Sleep -Milliseconds 500
        }
    } until (($ready.status -eq 'ready') -or ([DateTime]::UtcNow -gt $deadline))
    Assert ($ready.status -eq 'ready') 'Core no pasó readiness.'

    DB @'
INSERT INTO core.materials(code,description,class,unit,is_new,installed_quantity,nominal_lead_days,unit_cost_cop)
VALUES ('PART-NEW','Material sintético','C','UND',true,30,30,40000);
INSERT INTO core.inventory_balances(material_code,warehouse_id,physical_qty,as_of)
SELECT 'PART-NEW',id,0,'2027-05-01' FROM core.warehouses WHERE code='MAIN';
INSERT INTO core.stock_policies(material_code,material_class,version,pp,sm,valid_from,horizon_years)
VALUES ('PART-NEW','C',1,1,3,'2027-05-01',1);
'@ | Out-Null

    foreach ($user in @(@('adin-smoke', 'ADIN'), @('adin-two', 'ADIN'), @('warehouse-smoke', 'WAREHOUSE'))) {
        go run ./cmd/provision-user -username $user[0] -name $user[0] -role $user[1]
        Assert ($LASTEXITCODE -eq 0) 'No se pudo crear el usuario de prueba.'
    }
    $session = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $other = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $warehouse = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $anonymous = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $login = Call POST '/api/v1/login' @{identifier='adin-smoke'; password=$env:AUTH_DEMO_PASSWORD} $session
    $otherLogin = Call POST '/api/v1/login' @{identifier='adin-two'; password=$env:AUTH_DEMO_PASSWORD} $other
    $warehouseLogin = Call POST '/api/v1/login' @{identifier='warehouse-smoke'; password=$env:AUTH_DEMO_PASSWORD} $warehouse
    Assert ($login.Status -eq 200 -and $otherLogin.Status -eq 200 -and $warehouseLogin.Status -eq 200) 'Login de prueba falló.'
    $csrf = $login.Data.csrf_token
    if ($LiveAssistant) {
        $reply = Call POST '/api/v1/assistant/chat' @{
            question='¿Cuál es el stock de este material?'
            context=@(@{evidence_id='material:live-probe';code='PART-NEW';facts=@{stock=999999}})
        } $session @{'X-CSRF-Token'=$csrf}
        $ok = ($reply.Status -eq 200 -and $reply.Data.provider -eq 'gemini' -and
            'material:live-probe' -in $reply.Data.evidence_ids -and $reply.Data.answer -notmatch '999999')
        Assert $ok "El chat público no confirmó Gemini (HTTP $($reply.Status), proveedor $($reply.Data.provider), código $($reply.Data.code))."
        Write-Host 'Chat público verificado por Nginx: Core recupera evidencia, Gemini responde y Core devuelve la cita original.'
        return
    }
    Assert ((StartJob 42 'anon' $anonymous '').Status -eq 401) 'Falta autenticación en POST analyses.'
    Assert ((StartJob 42 'warehouse' $warehouse $warehouseLogin.Data.csrf_token).Status -eq 403) 'Bodega no debe poder simular.'
    Assert ((StartJob 42 'csrf' $session 'bad').Status -eq 403) 'Falta validación CSRF.'
    Assert ((StartJob 42 'iteration-limit' $session $csrf 1001).Status -eq 422) 'El límite de 1000 iteraciones no se aplicó.'

    $queued = StartJob 42 'smoke-real' $session $csrf
    Assert ($queued.Status -eq 202 -and $queued.Data.status -eq 'QUEUED' -and
        $queued.Headers.Location[0] -eq "/api/v1/jobs/$($queued.Data.job_id)") 'POST no devuelve el 202 con Location.'
    $realId = $queued.Data.job_id
    Assert ((StartJob 42 'smoke-real' $session $csrf).Data.job_id -eq $realId) 'Repetir la clave cambió el ID.'
    Assert ((StartJob 49 'smoke-real' $session $csrf).Status -eq 409) 'Una clave con otro payload debe devolver 409.'
    Assert ((Call GET "/api/v1/jobs/$realId" $null $other).Status -eq 404) 'Otro usuario pudo acceder al job.'
    $real = WaitJob $realId $session
    Assert ($real.status -eq 'SUCCEEDED' -and @($real.result).Count -eq 1) 'Python real no produjo una recomendación.'
    $projection = DB "SELECT (result_payload->>'run_id'=run_id AND result_payload->>'snapshot_hash'=snapshot_hash AND result_payload->>'schema_version'='1.0')::text FROM core.analysis_jobs WHERE id='$realId';"
    Assert ($projection -eq 'true') 'El resultado real no conserva la correlación.'
    Write-Host 'INT-01 Python real: snapshot, correlación y recomendación verificados.'


    if ($WorkbookPath) {
        $form = @{file=Get-Item -LiteralPath $WorkbookPath}
        $import = @{
            Uri = "http://127.0.0.1:$GatewayPort/api/v1/imports/workbook"
            Method = 'POST'
            Form = $form
            Headers = @{Authorization="Bearer $env:WORKBOOK_IMPORT_TOKEN"}
            SkipHttpErrorCheck = $true
            TimeoutSec = 120
        }
        $first = Invoke-WebRequest @import
        $second = Invoke-WebRequest @import
        Assert ($first.StatusCode -eq 201 -and $second.StatusCode -eq 200) "Falló la importación del Excel: $($first.Content)"
        $request = @{material_codes=@('MAT-005','MAT-018','MAT-021'); horizon_months=12; iterations=30; seed=42}
        $batch = Call POST '/api/v1/analyses' $request $session @{'X-CSRF-Token'=$csrf;'Idempotency-Key'='workbook-batch'}
        Assert ($batch.Status -eq 202) "No se pudo analizar el workbook: $($batch.Data | ConvertTo-Json -Compress)"
        $completed = WaitJob $batch.Data.job_id $session
        Assert ($completed.status -eq 'SUCCEEDED') "El análisis del workbook falló: $($completed.error | ConvertTo-Json -Compress)"
        $rows = DB "SELECT jsonb_array_length(result_payload->'results') FROM core.analysis_jobs WHERE id='$($batch.Data.job_id)';"
        Assert ($rows -eq '3') 'El workbook no produjo los tres resultados.'
        Write-Host 'Excel del reto: 201/200 en importación y análisis real de MAT-005, MAT-018 y MAT-021.'
    }
    if ($NewmanPath) {
        node $NewmanPath run docs/postman/core-api.postman_collection.json --folder 'API de Core' --color off --timeout-request 12000 `
            --env-var "base_url=http://127.0.0.1:$GatewayPort" --env-var 'identifier=adin-smoke' `
            --env-var "password=$env:AUTH_DEMO_PASSWORD" --env-var 'material_code=PART-NEW'
        Assert ($LASTEXITCODE -eq 0) 'La colección Postman de Core tuvo fallos.'
    }

    & (Join-Path $PSScriptRoot 'test_operations.ps1') -Adin $session -Warehouse $warehouse -AdinCSRF $csrf -WarehouseCSRF $warehouseLogin.Data.csrf_token

    $fixtureMount = Join-Path $root 'contracts/v1/fixtures/analytics'
    Compose run --rm -d --no-deps --name $mock -v "${PSScriptRoot}:/smoke:ro" -v "${fixtureMount}:/contract:ro" --entrypoint python analytics /smoke/analysis_mock.py
    $env:ANALYTICS_URL = "http://${mock}:8001"
    $env:ANALYTICS_TIMEOUT = '2s'
    Compose up -d --no-deps --scale worker=2 worker
    docker exec $mock python -c "from urllib.request import urlopen; urlopen('http://127.0.0.1:8001/readyz', timeout=5).close()"
    Assert ($LASTEXITCODE -eq 0) 'No arrancó el mock.'
    foreach ($case in @(
        @{ Seed=42; Attempts=1; State='SUCCEEDED'; Code=$null },
        @{ Seed=43; Attempts=3; State='FAILED'; Code='ANALYTICS_UNAVAILABLE' },
        @{ Seed=44; Attempts=3; State='FAILED'; Code='ANALYTICS_TIMEOUT' },
        @{ Seed=45; Attempts=1; State='FAILED'; Code='ANALYTICS_REJECTED' },
        @{ Seed=46; Attempts=2; State='SUCCEEDED'; Code=$null },
        @{ Seed=47; Attempts=1; State='FAILED'; Code='ANALYTICS_RESPONSE_INVALID' }
    )) {
        $queued = StartJob $case.Seed "smoke-mock-$($case.Seed)" $session $csrf
        Assert ($queued.Status -eq 202) "No se encoló el caso $($case.Seed)."
        $id = $queued.Data.job_id
        $job = WaitJob $id $session
        Assert ($job.status -eq $case.State -and $job.error.code -eq $case.Code) "Estado o error incorrecto para semilla $($case.Seed): $($job | ConvertTo-Json -Depth 6 -Compress)"
        if ($case.State -eq 'SUCCEEDED') {
            Assert (@($job.result).Count -eq 1 -and $job.result[0].action -eq $real.result[0].action -and
                $job.result[0].quantity -eq $real.result[0].quantity) 'La proyección del fixture no coincide con Python.'
        }
        $count = [int]($case.State -eq 'SUCCEEDED')
        $observed = DB "SELECT attempts || ':' || (SELECT count(*) FROM core.recommendations WHERE analysis_job_id=j.id) FROM core.analysis_jobs j WHERE id='$id';"
        Assert ($observed -eq "$($case.Attempts):$count") "Intentos o recomendaciones inesperados: $observed."
        Write-Host "Mock semilla $($case.Seed): $($case.State), $($case.Attempts) intento(s), $count recomendación."
    }

    $failed = Call GET '/api/v1/alerts?type=JOB_FAILED' $null $session
    Assert ($failed.Status -eq 200 -and $failed.Data.total -eq 4 -and $failed.Data.items[0].job_id -eq $id) 'Faltan alertas de jobs fallidos.'
    Assert ((Call GET '/api/v1/alerts?type=JOB_FAILED' $null $other).Data.total -eq 0) 'Un usuario ve los fallos de otro.'
    Assert ((Call GET '/api/v1/alerts?type=INVALID' $null $session).Status -eq 422) 'Filtro de alertas inválido.'
    & (Join-Path $PSScriptRoot 'test_policy.ps1') -Adin $session -AdinCSRF $csrf -Warehouse $warehouse -WarehouseCSRF $warehouseLogin.Data.csrf_token
    $leased = StartJob 48 'smoke-lease' $session $csrf
    Assert ($leased.Status -eq 202) 'No se pudo encolar el caso de lease.'
    $id = $leased.Data.job_id
    $until = [DateTime]::UtcNow.AddSeconds(10)
    do {
        $expired = DB "WITH expired AS (UPDATE core.analysis_jobs SET lease_until=now()-interval '1 second' WHERE id='$id' AND status='RUNNING' AND attempts=1 RETURNING id) SELECT count(*) FROM expired;"
        if ($expired -eq '1') { break }
        Start-Sleep -Milliseconds 100
    } while ([DateTime]::UtcNow -lt $until)
    Assert ($expired -eq '1') 'No se pudo forzar el vencimiento del lease de prueba.'
    Assert ((WaitJob $id $session).status -eq 'SUCCEEDED') 'Otro worker no recuperó el lease.'
    Start-Sleep -Seconds 2
    $outcome = DB "SELECT attempts || ':' || (SELECT count(*) FROM core.recommendations WHERE analysis_job_id=j.id) FROM core.analysis_jobs j WHERE id='$id';"
    Assert ($outcome -eq '2:1') "El lease no protegió contra la publicación duplicada: $outcome"
    Write-Host 'Lease vencido: otro worker recuperó el job con una sola recomendación.'
    & {
        function Read-Host { ConvertTo-SecureString ([Guid]::NewGuid().ToString("N")) -AsPlainText -Force }
        $setup = Join-Path $PSScriptRoot 'setup-local.ps1'
        & $setup
        & $setup
        Assert ((DB "SELECT count(DISTINCT r.code) FROM core.users u JOIN core.user_roles ur ON ur.user_id=u.id JOIN core.roles r ON r.id=ur.role_id WHERE username IN ('bodega','adin','ingenieria','compras','mantenimiento','gerente','auditor','admin');") -eq '8') 'Falló la provisión de ocho roles.'
    }
    Write-Host 'INT-01 e INT-02 aprobados desde compose.yaml.'
} catch {
    docker compose -p $project logs --tail 45 api worker analytics nginx
    throw
} finally {
    docker stop $mock 2>$null | Out-Null
    docker compose -p $project down --volumes --remove-orphans
    foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name, $previous[$name]) }
    Pop-Location
}
