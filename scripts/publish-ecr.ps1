#Requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-z]{2}(-[a-z0-9]+)+-\d+$')][string]$Region,
    [string]$AnalyticsPath,
    [string]$CoreRef = 'HEAD',
    [string]$AnalyticsRef = 'HEAD'
)

$ErrorActionPreference = 'Stop'
$corePath = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (!$AnalyticsPath) { $AnalyticsPath = Join-Path $corePath '../refineryguard-analytics' }
$AnalyticsPath = (Resolve-Path -LiteralPath $AnalyticsPath).Path
$coreSha = git -C $corePath rev-parse --verify --end-of-options "${CoreRef}^{commit}"
if ($LASTEXITCODE -ne 0) { throw "Referencia de Core invalida: $CoreRef" }
$analyticsSha = git -C $AnalyticsPath rev-parse --verify --end-of-options "${AnalyticsRef}^{commit}"
if ($LASTEXITCODE -ne 0) { throw "Referencia de Analytics invalida: $AnalyticsRef" }
$account = aws sts get-caller-identity --region $Region --query Account --output text
if ($LASTEXITCODE -ne 0 -or $account -notmatch '^\d{12}$') { throw 'No se pudo determinar la cuenta de AWS.' }
$registry = "$account.dkr.ecr.$Region.amazonaws.com"
Write-Host "Publicando en $registry desde $coreSha y $analyticsSha"

try {
    $ecrPassword = aws ecr get-login-password --region $Region
    if ($LASTEXITCODE -ne 0 -or !$ecrPassword) { throw 'No se pudo obtener el token de ECR.' }
    $ecrPassword | docker login --username AWS --password-stdin $registry | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "No se pudo iniciar sesion en $registry." }
} finally {
    Remove-Variable ecrPassword -ErrorAction SilentlyContinue
}

$scratch = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ("rg-ecr-" + [guid]::NewGuid().ToString('N')))
$destination = $scratch.FullName
try {
    foreach ($image in @(
        @{ key='core_image'; name='refineryguard-core'; path=$corePath; sha=$coreSha; dockerfile='infra/Dockerfile' },
        @{ key='analytics_image'; name='refineryguard-analytics'; path=$AnalyticsPath; sha=$analyticsSha; dockerfile='Dockerfile' }
    )) {
        $source = New-Item -ItemType Directory -Path (Join-Path $destination $image.name)
        $archive = Join-Path $destination ($image.name + '.tar')
        git -C $image.path archive --format=tar "--output=$archive" $image.sha
        if ($LASTEXITCODE -ne 0) { throw "Fallo git archive para $($image.name)." }
        tar -xf $archive -C $source.FullName
        if ($LASTEXITCODE -ne 0) { throw "No se pudo extraer el codigo de $($image.name)." }
        $dockerfile = Join-Path $source.FullName $image.dockerfile
        $tag = "git-$($image.sha)"
        $repositoryUri = "$registry/$($image.name)"
        docker buildx build --platform linux/amd64 --file $dockerfile --tag "${repositoryUri}:$tag" --push $source.FullName | Out-Host
        if ($LASTEXITCODE -ne 0) { throw "Fallo la publicacion de $($image.name)." }
        $digest = aws ecr describe-images --region $Region --repository-name $image.name --image-ids "imageTag=$tag" --query 'imageDetails[0].imageDigest' --output text
        if ($LASTEXITCODE -ne 0 -or $digest -notmatch '^sha256:[a-f0-9]{64}$') { throw "No se encontró el digest de $($image.name)." }
        Write-Output ('{0} = "{1}@{2}"' -f $image.key, $repositoryUri, $digest)
    }
} finally {
    $resolved = (Resolve-Path -LiteralPath $destination).Path
    if ($resolved -eq $destination -and $scratch.Name -match '^rg-ecr-[a-f0-9]{32}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
