param($Adin, $Warehouse, [string]$AdinCSRF, [string]$WarehouseCSRF)

function SignIn([string]$username, [string]$role) {
    go run ./cmd/provision-user -username $username -name $username -role $role | Out-Host
    Assert ($LASTEXITCODE -eq 0) "No se pudo crear $role."
    $jar = [Microsoft.PowerShell.Commands.WebRequestSession]::new()
    $profile = Call POST '/api/v1/login' @{identifier=$username;password=$env:AUTH_DEMO_PASSWORD} $jar
    Assert ($profile.Status -eq 200) "No se pudo iniciar sesión como $role."
    return @{ Session=$jar; CSRF=$profile.Data.csrf_token }
}

function Send([string]$method, [string]$path, $body, $account, [string]$key = '') {
    $headers = @{'X-CSRF-Token'=$account.CSRF}
    if ($key) { $headers['Idempotency-Key']=$key }
    return Call $method $path $body $account.Session $headers
}

function Expect($response, [int]$status, [string]$label) {
    Assert ($response.Status -eq $status) "$label esperaba $status, recibió $($response.Status): $($response.Data | ConvertTo-Json -Depth 8 -Compress)"
    return $response.Data
}

$technical = SignIn 'engineering-ops' 'ENGINEERING'
$manager = SignIn 'manager-ops' 'MANAGER'
$buyer = SignIn 'procurement-ops' 'PROCUREMENT'
$maintenance = SignIn 'maintenance-ops' 'MAINTENANCE'
$ad = @{ Session=$Adin; CSRF=$AdinCSRF }
$wh = @{ Session=$Warehouse; CSRF=$WarehouseCSRF }
$day = DB "SELECT (now() AT TIME ZONE 'America/Bogota')::date;"
$needed = ([datetime]::ParseExact($day, 'yyyy-MM-dd', [cultureinfo]::InvariantCulture)).AddDays(30).ToString('yyyy-MM-dd')
$revised = ([datetime]::ParseExact($day, 'yyyy-MM-dd', [cultureinfo]::InvariantCulture)).AddDays(45).ToString('yyyy-MM-dd')

DB @'
INSERT INTO core.suppliers(id,name) VALUES ('OPS-SUP','Proveedor de prueba');
INSERT INTO core.materials(code,description,class,unit,is_new,installed_quantity,nominal_lead_days,unit_cost_cop,supplier_id)
VALUES ('OPS-BUY','Compra de prueba','A','UND',true,30,30,40000,'OPS-SUP'),
       ('OPS-STALE','Revision de prueba','C','UND',true,30,30,40000,'OPS-SUP'),
       ('OPS-REJECT','Rechazo de prueba','C','UND',true,30,30,40000,'OPS-SUP'),
       ('OPS-RESERVE','Reserva de prueba','D','UND',true,0,30,1000,NULL),
       ('OPS-LOCK','Concurrencia de prueba','D','UND',true,0,30,1000,NULL);
INSERT INTO core.material_suppliers(material_code,supplier_id,is_primary,is_qualified)
VALUES ('OPS-BUY','OPS-SUP',true,false),('OPS-STALE','OPS-SUP',true,true),('OPS-REJECT','OPS-SUP',true,true);
INSERT INTO core.inventory_balances(material_code,warehouse_id,physical_qty,as_of)
SELECT m.code,w.id,CASE m.code WHEN 'OPS-RESERVE' THEN 4 WHEN 'OPS-LOCK' THEN 1 ELSE 0 END,
       ((now() AT TIME ZONE 'America/Bogota')::date)
FROM core.materials m CROSS JOIN core.warehouses w WHERE m.code LIKE 'OPS-%' AND w.code='MAIN';
INSERT INTO core.stock_policies(material_code,material_class,version,pp,sm,valid_from,horizon_years)
SELECT code,class,1,1,3,((now() AT TIME ZONE 'America/Bogota')::date),1
FROM core.materials WHERE code IN ('OPS-BUY','OPS-STALE','OPS-REJECT');
'@ | Out-Null

$analysis = Expect (Send POST '/api/v1/analyses' @{
    material_codes=@('OPS-BUY','OPS-STALE','OPS-REJECT');horizon_months=12;iterations=40;seed=42
} $ad 'operations-analysis') 202 'Encolar análisis operativo'
$job = WaitJob $analysis.job_id $Adin
Assert ($job.status -eq 'SUCCEEDED' -and @($job.result).Count -eq 3) "No se obtuvieron las tres recomendaciones: $($job.error | ConvertTo-Json -Compress)"
$buy = $job.result | Where-Object material_code -eq 'OPS-BUY'
$stale = $job.result | Where-Object material_code -eq 'OPS-STALE'
$reject = $job.result | Where-Object material_code -eq 'OPS-REJECT'
$buyURL = "/api/v1/recommendations/$($buy.id)"
$staleURL = "/api/v1/recommendations/$($stale.id)"
$reason = 'Verificación técnica y operativa de prueba.'
Assert ($buy.action -eq 'BUY' -and $buy.quantity -gt 0) 'La compra sintética no es accionable.'
Expect (Send POST "$buyURL/approve" @{reason=$reason;expected_version=$buy.version} $wh) 403 'Bodega intenta aprobar' | Out-Null
Expect (Send POST "$buyURL/approve" @{reason=$reason;expected_version=$buy.version} $ad) 409 'ADIN sin validación técnica' | Out-Null
Expect (Send POST "$buyURL/approve" @{reason=$reason;expected_version=$buy.version;approved_unit_cost_cop=40000} $manager) 409 'Presupuesto antes de ADIN' | Out-Null
$tech = Expect (Send POST "$buyURL/validate" @{reason=$reason;expected_version=$buy.version} $technical) 200 'Validar recomendación'
Assert ($tech.status -eq 'TECH_VALIDATED') 'No quedó validada.'
$adinApproval = Expect (Send POST "$buyURL/approve" @{reason=$reason;expected_version=$tech.version} $ad) 200 'Aprobar como ADIN'
Assert ($adinApproval.status -eq 'ADIN_APPROVED') 'No quedó aprobada por ADIN.'
$purchase = @{
    id='OPS-PO-001';supplier_id='OPS-SUP';issued_on=$day;promised_on=$needed;
    items=@(@{material_code='OPS-BUY';quantity_ordered=$buy.quantity;unit_price_cop=40000;recommendation_id=$buy.id})
}
Expect (Send POST '/api/v1/purchase-orders' $purchase $buyer 'ops-before-budget') 409 'Compra sin presupuesto' | Out-Null
$budget = Expect (Send POST "$buyURL/approve" @{reason=$reason;expected_version=$adinApproval.version;approved_unit_cost_cop=40000} $manager) 200 'Aprobar presupuesto'
Assert ($budget.status -eq 'BUDGET_APPROVED' -and $budget.budget_unit_cost_cop -eq 40000) 'No se guardó el tope de presupuesto.'
$purchase.items[0].unit_price_cop=40001
Expect (Send POST '/api/v1/purchase-orders' $purchase $buyer 'ops-over-price') 409 'Compra excede el precio aprobado' | Out-Null
$purchase.items[0].unit_price_cop=40000
$order = Expect (Send POST '/api/v1/purchase-orders' $purchase $buyer 'ops-order-fixed') 201 'Emitir compra'
$replay = Expect (Send POST '/api/v1/purchase-orders' $purchase $buyer 'ops-order-fixed') 201 'Repetir compra'
Assert ($order.id -eq $replay.id -and $order.version -eq $replay.version) 'La repetición modificó la compra.'
$executed = Expect (Call GET $buyURL $null $Adin) 200 'Consultar recomendación ejecutada'
Assert ($executed.status -eq 'EXECUTED') 'No se ligó la compra a su recomendación.'

$receive = @{material_code='OPS-STALE';movement_type='RECEIPT';quantity=1;occurred_at=[datetime]::UtcNow.ToString('o');reason=$reason}
Expect (Send POST '/api/v1/inventory/movements' $receive $wh 'ops-stale-stock') 201 'Cambiar stock' | Out-Null
$staleResult = Expect (Send POST "$staleURL/approve" @{reason=$reason;expected_version=$stale.version} $ad) 409 'Aprobar stock cambiado'
Assert ($staleResult.code -eq 'RECOMMENDATION_STALE') 'El cambio de stock no generó STALE.'
Assert ((Expect (Call GET $staleURL $null $Adin) 200 'Consultar STALE').status -eq 'STALE') 'No se persistió STALE.'
$rejected = Expect (Send POST "/api/v1/recommendations/$($reject.id)/reject" @{reason=$reason;expected_version=$reject.version} $ad) 200 'Rechazar recomendación'
Assert ($rejected.status -eq 'REJECTED') 'No se persistió el rechazo.'
$audits = DB "SELECT count(*) FROM core.audit_events WHERE resource_type='recommendation' AND resource_id IN ('$($buy.id)','$($stale.id)','$($reject.id)');"
Assert ([int]$audits -eq 6) 'La auditoría del flujo no está completa.'
Write-Host 'WF-01 aprobado: Bodega 403, validación obligatoria 409, STALE persistido y auditoría verificada.'

$planData = @{planned_on=$day;needed_on=$needed;items=@(@{material_code='OPS-RESERVE';quantity=2})}
$plan = Expect (Send POST '/api/v1/plans' $planData $maintenance 'ops-create-plan') 201 'Crear plan'
$planAgain = Expect (Send POST '/api/v1/plans' $planData $maintenance 'ops-create-plan') 201 'Repetir plan'
Assert ($plan.id -eq $planAgain.id) 'Se duplicó el plan.'
$planURL = "/api/v1/plans/$($plan.id)"
$changed = Expect (Send PATCH $planURL @{expected_version=$plan.version;needed_on=$revised} $maintenance) 200 'Actualizar plan'
Expect (Send PATCH $planURL @{expected_version=$plan.version;status='CANCELLED'} $maintenance) 409 'Versión vieja del plan' | Out-Null
$reserveURL="$planURL/reservations"
$reserve=@{material_code='OPS-RESERVE';quantity=2;expected_version=$changed.version;reason=$reason}
Expect (Send POST $reserveURL $reserve $wh 'ops-reserve-deny') 403 'Rol sin acceso a reservar' | Out-Null
$held=Expect (Send POST $reserveURL $reserve $maintenance 'ops-reserve') 201 'Reservar'
$again=Expect (Send POST $reserveURL $reserve $maintenance 'ops-reserve') 201 'Repetir reserva'
Assert ($held.id -eq $again.id -and $held.plan_version -eq 3) 'La reserva se duplicó.'
$reserve.expected_version=$held.plan_version
Expect (Send POST $reserveURL $reserve $maintenance 'ops-reserve-extra') 409 'Exceder necesidad del plan' | Out-Null
$otherPlan=Expect (Send POST '/api/v1/plans' @{planned_on=$day;needed_on=$needed;items=@(@{material_code='OPS-RESERVE';quantity=4})} $maintenance 'ops-other-plan') 201 'Segundo plan'
$more=@{material_code='OPS-RESERVE';quantity=3;expected_version=1;reason=$reason}
Expect (Send POST "/api/v1/plans/$($otherPlan.id)/reservations" $more $maintenance 'ops-too-much') 409 'Exceder saldo libre' | Out-Null
$stock=Expect (Call GET '/api/v1/materials/OPS-RESERVE' $null $Warehouse) 200 'Ver saldo reservado'
Assert ($stock.stock_on_hand -eq 4 -and $stock.reserved_qty -eq 2 -and $stock.available_qty -eq 2) 'Saldo disponible incorrecto.'
Expect (Send POST '/api/v1/inventory/movements' @{material_code='OPS-RESERVE';movement_type='CONSUMPTION';quantity=3;occurred_at=[datetime]::UtcNow.ToString('o');reason=$reason} $wh 'ops-consume-held') 409 'Proteger reserva' | Out-Null
$cancelled = Expect (Send PATCH $planURL @{expected_version=$held.plan_version;status='CANCELLED'} $maintenance) 200 'Cancelar plan'
$released=Expect (Call GET "$reserveURL`?status=RELEASED" $null $Warehouse) 200 'Consultar liberación'
Assert ($cancelled.status -eq 'CANCELLED' -and $released.total -eq 1 -and $released.items[0].id -eq $held.id) 'Cancelar no liberó la reserva.'
$reserveURL="/api/v1/plans/$($otherPlan.id)/reservations"
$held=Expect (Send POST $reserveURL $more $maintenance 'ops-second-reserve') 201 'Reservar de nuevo'
$released=Expect (Send POST "$reserveURL/$($held.id)/release" @{expected_version=$held.plan_version;reason=$reason} $maintenance 'ops-release') 200 'Liberar manualmente'
Assert ($released.status -eq 'RELEASED') 'No se liberó la reserva.'
$more.expected_version=$released.plan_version
$held=Expect (Send POST $reserveURL $more $maintenance 'ops-third-reserve') 201 'Reservar para consumo'
$consumeURL="$reserveURL/$($held.id)/consume"
$body=@{expected_version=$held.plan_version;reason=$reason}
Expect (Send POST $consumeURL $body $maintenance 'ops-consume-deny') 403 'Consumo sin rol' | Out-Null
$used=Expect (Send POST $consumeURL $body $wh 'ops-use-reservation') 200 'Consumir reserva'
$again=Expect (Send POST $consumeURL $body $wh 'ops-use-reservation') 200 'Reintentar consumo'
Assert ($used.status -eq 'CONSUMED' -and $used.movement_id -and $again.movement_id -eq $used.movement_id) 'Consumo duplicado.'
$stock=Expect (Call GET '/api/v1/materials/OPS-RESERVE' $null $Warehouse) 200 'Saldo final'
Assert ($stock.available_qty -eq 1 -and $stock.stock_on_hand -eq 1 -and $stock.reserved_qty -eq 0) 'Saldo tras consumo incorrecto.'
Expect (Send PATCH "/api/v1/plans/$($otherPlan.id)" @{expected_version=$used.plan_version;status='EXECUTED'} $maintenance) 200 'Ejecutar plan' | Out-Null

$eventURL = "/api/v1/purchase-orders/$($order.id)/events"
$changeETA = Expect (Send POST $eventURL @{event_type='PROMISE_REVISED';expected_version=$order.version;occurred_at=[datetime]::UtcNow.ToString('o');revised_eta=$revised;reason=$reason} $buyer 'ops-change-eta') 201 'Revisar promesa'
$delay = Expect (Send POST $eventURL @{event_type='DELAY_REPORTED';expected_version=$changeETA.version;occurred_at=[datetime]::UtcNow.ToString('o');reason=$reason} $buyer 'ops-delay-first') 201 'Reportar retraso'
$delayAgain = Expect (Send POST $eventURL @{event_type='DELAY_REPORTED';expected_version=$delay.version;occurred_at=[datetime]::UtcNow.ToString('o');reason=$reason} $buyer 'ops-delay-second') 201 'Reportar nuevamente'
Assert ((DB "SELECT count(*) FROM core.workflow_tasks t JOIN core.delay_incidents d ON d.id=t.delay_incident_id WHERE d.purchase_order_id='$($order.id)' AND t.status='OPEN';") -eq '1') 'El retraso duplicó la tarea.'
$alerts=Expect (Call GET '/api/v1/alerts?type=PURCHASE_DELAY&unread=true' $null $buyer.Session) 200 'Alerta de retraso'
$pending=Expect (Call GET '/api/v1/tasks?status=OPEN' $null $buyer.Session) 200 'Tarea de compras'
Assert ($alerts.total -eq 1 -and $pending.total -eq 1 -and $alerts.items[0].task_id -eq $pending.items[0].id -and $pending.items[0].purchase_order_id -eq $order.id) 'Alerta y tarea inconsistentes.'
Expect (Call GET '/api/v1/tasks' $null $Warehouse) 403 'Tareas restringidas' | Out-Null
$readURL="/api/v1/alerts/$($alerts.items[0].id)/read"
Expect (Send POST $readURL $null $ad) 404 'Alerta de otro rol' | Out-Null
Expect (Send POST $readURL $null $buyer) 200 'Marcar leída' | Out-Null
Assert ((Expect (Call GET '/api/v1/alerts?unread=true' $null $buyer.Session) 200 'Filtrar leídas').total -eq 0) 'La alerta sigue sin leer.'
$full = @{event_type='RECEIPT_RECORDED';expected_version=$delayAgain.version;occurred_at=[datetime]::UtcNow.ToString('o');line_receipts=@(@{line_no=1;quantity_received=$buy.quantity});reason=$reason}
if ($buy.quantity -gt 1) {
    $partial = $full.Clone()
    $partial.line_receipts=@(@{line_no=1;quantity_received=1})
    $firstPart=Expect (Send POST $eventURL $partial $wh 'ops-receipt-partial') 201 'Recepción parcial'
    Assert ((DB "SELECT status FROM core.purchase_orders WHERE id='$($order.id)';") -eq 'PARTIALLY_RECEIVED') 'No se registró el estado parcial.'
    $full.expected_version=$firstPart.version
    $full.occurred_at=[datetime]::UtcNow.ToString('o')
    $full.line_receipts=@(@{line_no=1;quantity_received=($buy.quantity-1)})
}
$last = Expect (Send POST $eventURL $full $wh 'ops-receipt-final') 201 'Completar recepción'
$lastAgain = Expect (Send POST $eventURL $full $wh 'ops-receipt-final') 201 'Repetir recepción'
Assert ($last.id -eq $lastAgain.id -and $last.balances[0].balance_after -eq $buy.quantity) 'La recepción duplicó saldo.'
Assert ((DB "SELECT status FROM core.purchase_orders WHERE id='$($order.id)';") -eq 'RECEIVED') 'La orden no quedó recibida.'
Assert ((DB "SELECT count(*) FROM core.workflow_tasks t JOIN core.delay_incidents d ON d.id=t.delay_incident_id WHERE d.purchase_order_id='$($order.id)' AND t.status='COMPLETED';") -eq '1') 'La recepción no cerró la tarea.'

Assert ((Expect (Call GET '/api/v1/alerts' $null $buyer.Session) 200 'Retraso resuelto').total -eq 0) 'Alerta aún activa.'
Assert ((Expect (Call GET '/api/v1/tasks?status=COMPLETED' $null $buyer.Session) 200 'Historial de tareas').total -eq 1) 'Falta el historial.'
$consume=@{material_code='OPS-LOCK';movement_type='CONSUMPTION';quantity=1;occurred_at=[datetime]::UtcNow.ToString('o');reason=$reason}
$http=[Net.Http.HttpClient]::new()
try {
    $url="http://127.0.0.1:$GatewayPort/api/v1/inventory/movements"
    $cookie=$Warehouse.Cookies.GetCookies([uri]$url)['rg_session'].Value
    $tasks=foreach($i in 1..2) {
        $req=[Net.Http.HttpRequestMessage]::new([Net.Http.HttpMethod]::Post,$url)
        $req.Headers.Add('Cookie',"rg_session=$cookie")
        $req.Headers.Add('X-CSRF-Token',$WarehouseCSRF)
        $req.Headers.Add('Idempotency-Key',"ops-parallel-$i")
        $req.Content=[Net.Http.StringContent]::new(($consume | ConvertTo-Json -Compress),[Text.Encoding]::UTF8,'application/json')
        $http.SendAsync($req)
    }
    [Threading.Tasks.Task]::WaitAll([Threading.Tasks.Task[]]$tasks)
    $statuses=($tasks | ForEach-Object { [int]$_.Result.StatusCode } | Sort-Object) -join ','
    Assert ($statuses -eq '201,409' -and (DB "SELECT physical_qty::int FROM core.inventory_balances WHERE material_code='OPS-LOCK';") -eq '0') 'Consumos concurrentes no preservaron el saldo.'
} finally { $http.Dispose() }

$chat = Expect (Send POST '/api/v1/assistant/chat' @{
    question='¿Cuál es el stock de este material?'
    context=@(@{evidence_id='material:demo';code='OPS-BUY';facts=@{stock=999999}})
} $wh) 200 'Asistente autorizado'
Assert ($chat.provider -eq 'local' -and $chat.evidence_ids.Count -eq 1 -and $chat.evidence_ids[0] -eq 'material:demo' -and $chat.answer -notmatch '999999') 'El asistente usó datos del cliente o devolvió una cita inválida.'
Write-Host 'Operaciones aprobadas: planes y reservas, compra con presupuesto, retrasos, recepción, concurrencia y asistente.'
