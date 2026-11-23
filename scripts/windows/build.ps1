param([switch]$Cli, [switch]$Help)
$ErrorActionPreference = 'Stop'
$tmp = $null
try {
    if ($Help) { Write-Output 'Usage: build.ps1 -Cli (Windows desktop app is not yet supported)'; exit 0 }
    if (-not $Cli) { throw 'Windows desktop app is not yet supported. Use -Cli to build the gateway CLI.' }
    . (Join-Path $PSScriptRoot 'common.ps1')
    $arch = Get-HostArch
    Assert-GoVersion
    $root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
    $out = Join-Path $root "dist/windows-$arch"
    New-Item -ItemType Directory -Force -Path $out | Out-Null
    $tmp = Join-Path $out ('.decision-gateway-' + [guid]::NewGuid().ToString('N') + '.exe')
    $oldToolchain = $env:GOTOOLCHAIN; $oldCgo = $env:CGO_ENABLED; $oldOs = $env:GOOS; $oldArch = $env:GOARCH
    try {
        $env:GOTOOLCHAIN = 'local'; $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = $arch
        Push-Location $root
        try { & go build -o $tmp ./cmd/decision-gateway; if ($LASTEXITCODE -ne 0) { throw 'Build failed.' } } finally { Pop-Location }
    } finally { $env:GOTOOLCHAIN = $oldToolchain; $env:CGO_ENABLED = $oldCgo; $env:GOOS = $oldOs; $env:GOARCH = $oldArch }
    $target = Join-Path $out 'decision-gateway.exe'
    Move-Item -Force -LiteralPath $tmp -Destination $target
    Write-Output $target
} catch { Write-Error $_; exit 1 } finally { if ($tmp -and (Test-Path -LiteralPath $tmp)) { Remove-Item -LiteralPath $tmp -Force } }
