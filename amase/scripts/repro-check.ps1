param(
    [ValidatePattern('\A[A-Za-z0-9._+-]+\z')]
    [string]$Version = '0.0.0-dry-run'
)

$ErrorActionPreference = 'Stop'
$moduleDir = Convert-Path -LiteralPath (Join-Path $PSScriptRoot '..')
$goHostJson = & go env -json GOHOSTOS GOHOSTARCH
if ($LASTEXITCODE -ne 0) { throw 'Could not read the Go host platform.' }
$goHost = $goHostJson | ConvertFrom-Json
$binary = if ($goHost.GOHOSTOS -eq 'windows') { 'amase.exe' } else { 'amase' }

$previousGoOS = $env:GOOS
$previousGoArch = $env:GOARCH
$previousCgoEnabled = $env:CGO_ENABLED
$previousGoCache = $env:GOCACHE
$tempParent = (Get-Item -LiteralPath ([IO.Path]::GetTempPath())).FullName
$tempRoot = New-Item -ItemType Directory -Path (Join-Path $tempParent "amase-repro-$([Guid]::NewGuid().ToString('N'))")

function Get-BuildHash([string]$Name) {
    $buildDir = New-Item -ItemType Directory -Path (Join-Path $tempRoot.FullName $Name)
    $binaryPath = Join-Path $buildDir.FullName $binary
    $env:GOCACHE = Join-Path $buildDir.FullName 'cache'
    & go -C $moduleDir build -trimpath -buildvcs=false "-ldflags=-s -w -buildid= -X main.version=$Version" `
        -o $binaryPath ./cmd/amase
    if ($LASTEXITCODE -ne 0) { throw "The $Name release build failed (exit $LASTEXITCODE)." }
    (Get-FileHash -LiteralPath $binaryPath -Algorithm SHA256).Hash.ToLowerInvariant()
}

try {
    $env:GOOS = $goHost.GOHOSTOS
    $env:GOARCH = $goHost.GOHOSTARCH
    $env:CGO_ENABLED = '0'

    $firstHash = Get-BuildHash -Name 'first'
    Write-Output "Build 1 SHA-256: $firstHash"
    $secondHash = Get-BuildHash -Name 'second'
    Write-Output "Build 2 SHA-256: $secondHash"
    if ($firstHash -ne $secondHash) { throw 'The release builds produced different hashes.' }
} finally {
    $env:GOOS = $previousGoOS
    $env:GOARCH = $previousGoArch
    $env:CGO_ENABLED = $previousCgoEnabled
    $env:GOCACHE = $previousGoCache
    if ($tempRoot.Parent.FullName -eq $tempParent) {
        Remove-Item -LiteralPath $tempRoot.FullName -Recurse -Force
    }
}
