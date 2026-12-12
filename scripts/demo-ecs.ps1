param([switch]$MaterialDemo, [switch]$SoloAdin)
$ErrorActionPreference = 'Stop'
function Invoke-DemoAws {
    $raw = aws @args --region us-east-1 --no-cli-pager --output json
    if ($LASTEXITCODE -ne 0) { throw "Fallo de AWS CLI en $($args[1])" }
    if ($raw) { $raw | ConvertFrom-Json }
}
$cluster = 'refineryguard'
$service = (Invoke-DemoAws ecs describe-services --cluster $cluster --services refineryguard-worker).services[0]
if (!$service.taskDefinition -or $service.taskDefinition -notlike 'arn:aws:ecs:us-east-1:597088021992:task-definition/refineryguard-worker:*') { throw 'Verifica cuenta y servicio worker' }
$worker = (Invoke-DemoAws ecs describe-task-definition --task-definition $service.taskDefinition).taskDefinition
$app = $worker.containerDefinitions[0]
$script = @'
set -eu
export PGHOST="$DB_HOST" PGPORT="$DB_PORT" PGDATABASE="$DB_NAME" PGUSER="$DB_USER"
export PGPASSWORD="$DB_PASSWORD" PGSSLMODE="$DB_SSLMODE" PGSSLROOTCERT="$DB_SSLROOTCERT" PGCONNECT_TIMEOUT=10
for pair in $ACCOUNTS; do
  user=$(echo "$pair" | cut -d: -f1)
  role=$(echo "$pair" | cut -d: -f2)
  exists=$(psql -XAtq -v ON_ERROR_STOP=1 -c "SELECT 1 FROM core.users WHERE username='$user'")
  if [ "$exists" = 1 ]; then echo "Ya existe $user"; continue; fi
  /app/refineryguard-provision-user -username "$user" -name "$user" -role "$role"
done
if [ "$SEED_DEMO" = True ]; then
psql -X -v ON_ERROR_STOP=1 <<'SQL'
BEGIN;
SELECT NOT EXISTS (SELECT FROM core.materials) AS empty_catalog \gset
\if :empty_catalog
INSERT INTO core.suppliers(id,name) VALUES ('DEMO-P01','Proveedor ficticio');
INSERT INTO core.materials(code,description,class,unit,installed_quantity,nominal_lead_days,unit_cost_cop,supplier_id,family)
VALUES ('DEMO-001','Filtro de prueba','B','UN',20,30,50000,'DEMO-P01','Filtros');
INSERT INTO core.material_suppliers(material_code,supplier_id,is_primary,is_qualified) VALUES ('DEMO-001','DEMO-P01',true,true);
INSERT INTO core.inventory_balances(material_code,warehouse_id,physical_qty,as_of)
VALUES ('DEMO-001',(SELECT id FROM core.warehouses WHERE code='MAIN'),4,'2026-11-30');
INSERT INTO core.stock_policies(material_code,material_class,version,pp,sm,valid_from,horizon_years)
VALUES ('DEMO-001','B',1,5,12,'2026-01-01',1);
INSERT INTO core.monthly_history(material_code,month,demand,consumption)
SELECT 'DEMO-001', date '2023-12-01' + n * interval '1 month', 3+n%4, 3+n%4 FROM generate_series(0,35) AS n;
\endif
COMMIT;
SQL
fi
'@
$accounts = 'adin:ADIN'
if (!$SoloAdin) { $accounts += ' bodega:WAREHOUSE ingenieria:ENGINEERING compras:PROCUREMENT mantenimiento:MAINTENANCE gerente:MANAGER auditor:AUDITOR admin:ADMIN' }
$definition = @{
    family='refineryguard-demo-users'; requiresCompatibilities=@('FARGATE'); networkMode='awsvpc'
    cpu=$worker.cpu; memory=$worker.memory; executionRoleArn=$worker.executionRoleArn
    containerDefinitions=@(@{
        name='app'; image=$app.image; essential=$true; entryPoint=@('/bin/sh','-c')
        command=@($script.Replace("`r",''))
        environment=@($app.environment | Where-Object { $_.name -like 'DB_*' }) + @(
            @{name='ACCOUNTS';value=$accounts}, @{name='SEED_DEMO';value=$MaterialDemo.IsPresent.ToString()}
        )
        secrets=@($app.secrets | Where-Object { $_.name -eq 'DB_PASSWORD' })
        logConfiguration=$app.logConfiguration
    })
}
$pass = Read-Host 'Clave temporal de demo (12 caracteres ASCII)' -AsSecureString
$plain = [System.Net.NetworkCredential]::new('', $pass).Password
if ($plain -cnotmatch '^[!-~]{12}$') { throw 'Usa 12 caracteres ASCII sin espacios' }
$file = New-TemporaryFile
$arn = $null
try {
    $definition | ConvertTo-Json -Depth 15 | Set-Content -LiteralPath $file.FullName -Encoding ascii
    $arn = (Invoke-DemoAws ecs register-task-definition --cli-input-json "file://$($file.FullName)").taskDefinition.taskDefinitionArn
    if (!$arn) { throw 'No se registro la tarea' }
    $request = @{
        cluster=$cluster; launchType='FARGATE'; taskDefinition=$arn; networkConfiguration=$service.networkConfiguration
        overrides=@{containerOverrides=@(@{name='app';environment=@(@{name='AUTH_DEMO_PASSWORD';value=$plain})})}
    }
    $request | ConvertTo-Json -Depth 15 | Set-Content -LiteralPath $file.FullName -Encoding ascii
    $run = Invoke-DemoAws ecs run-task --cli-input-json "file://$($file.FullName)" --query '{ids:tasks[].taskArn,failures:failures}'
    if (!$run.ids) { throw ($run.failures | ConvertTo-Json) }
    $task = $run.ids[0]
    Write-Host "Tarea $task"
} finally {
    Remove-Item -LiteralPath $file.FullName
    if ($arn) { Invoke-DemoAws ecs deregister-task-definition --task-definition $arn | Out-Null }
}
Invoke-DemoAws ecs wait tasks-stopped --cluster $cluster --tasks $task
$status = Invoke-DemoAws ecs describe-tasks --cluster $cluster --tasks $task --query 'tasks[0].{exitCode:containers[0].exitCode,reason:stoppedReason,detail:containers[0].reason}'
$status
if ($null -eq $status.exitCode -or $status.exitCode -ne 0) { throw "Revisa /ecs/refineryguard-worker en CloudWatch, stream app/app/$($task.Split('/')[-1])" }
Write-Host 'Listo. Las cuentas existentes conservaron su clave y rol.'
