param($Adin,[string]$AdinCSRF,$Warehouse,[string]$WarehouseCSRF)

# The mock responds with a different approved proposal for each seed.
$engineer=[Microsoft.PowerShell.Commands.WebRequestSession]::new()
$login=Call POST '/api/v1/login' @{identifier='engineering-ops';password=$env:AUTH_DEMO_PASSWORD} $engineer
Assert ($login.Status -eq 200) 'Falló el login de Ingeniería.'
$engineerHeaders=@{'X-CSRF-Token'=$login.Data.csrf_token}
$headers=@{'X-CSRF-Token'=$AdinCSRF}
DB "UPDATE core.stock_policies SET valid_from=valid_from-1 WHERE material_code='OPS-BUY';" | Out-Null
function Request-PolicyReview([int]$seed,[string]$key) {
    $req=@{material_codes=@('OPS-BUY');horizon_months=12;iterations=50;seed=$seed}
    $queued=Call POST '/api/v1/analyses' $req $Adin @{'X-CSRF-Token'=$AdinCSRF;'Idempotency-Key'=$key}
    Assert ($queued.Status -eq 202) 'No se encoló la revisión.'
    $job=WaitJob $queued.Data.job_id $Adin
    $rec=$job.result[0]
    Assert ($rec.action -eq 'REVIEW_POLICY' -and $rec.requires_technical -and $rec.proposed_policy.pp -eq 2) 'Falta propuesta o regla técnica de clase A.'
    $url="/api/v1/recommendations/$($rec.id)"
    $body=@{expected_version=1;reason='Revisión técnica de la propuesta.'}
    Assert ((Call POST "$url/approve" $body $Adin $headers).Status -eq 409) 'Se omitió la validación técnica.'
    Assert ((Call POST "$url/validate" $body $engineer $engineerHeaders).Status -eq 200) 'Falló la validación.'
    $body.expected_version=2
    Assert ((Call POST "$url/approve" $body $Adin $headers).Data.status -eq 'ADIN_APPROVED') 'Falló la aprobación.'
    return $url
}

$first=Request-PolicyReview 49 'policy-first'
$stale=Request-PolicyReview 50 'policy-older-snapshot'
$body=@{expected_version=3;reason='Aplicar la política aprobada.'}
Assert ((Call POST "$first/apply-policy" $body $Warehouse @{'X-CSRF-Token'=$WarehouseCSRF}).Status -eq 403) 'Rol indebido aplicó la política.'
Assert ((Call POST "$first/apply-policy" ($body+@{pp=99}) $Adin $headers).Status -eq 422) 'Se aceptó PP del cliente.'
$applied=Call POST "$first/apply-policy" $body $Adin $headers
Assert ($applied.Data.status -eq 'EXECUTED' -and $applied.Data.version -eq 4) "No se aplicó la política: $($applied.Data | ConvertTo-Json -Compress)"
Assert ((Call POST "$first/apply-policy" $body $Adin $headers).Status -eq 409) 'Aplicación duplicada.'
Assert ((Call POST "$stale/apply-policy" $body $Adin $headers).Data.code -eq 'RECOMMENDATION_STALE') 'No se detectó el cambio de política.'
$second=Request-PolicyReview 50 'policy-same-day'
Assert ((Call POST "$second/apply-policy" $body $Adin $headers).Status -eq 200) 'No se aplicó la segunda revisión del día.'
$policy=(Call GET '/api/v1/materials/OPS-BUY' $null $Adin).Data.policy
Assert ($policy.version -eq 3 -and $policy.pp -eq 2 -and $policy.sm -eq 6) 'PP/SM o versión incorrectos.'
Assert ((DB "SELECT count(*) FROM core.audit_events WHERE resource_type='stock_policy' AND resource_id='OPS-BUY' AND before_state IS NOT NULL AND after_state IS NOT NULL;") -eq '2') 'Auditoría de políticas incompleta.'
Assert ((DB "SELECT count(*) FROM core.stock_policies WHERE material_code='OPS-BUY' AND NOT is_current AND valid_to IS NOT NULL;") -eq '1') 'Falta el período anterior.'
Write-Host 'Políticas verificadas: aprobación, auditoría, doble aplicación, cambio de vigencia y STALE.'
