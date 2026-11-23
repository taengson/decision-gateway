$ErrorActionPreference = 'Stop'
try {
    . (Join-Path $PSScriptRoot 'common.ps1')
    $null = Get-HostArch
    if (Test-GoVersion) { Write-Output 'Go 1.22 or newer is already available.'; exit 0 }
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) { throw 'winget is unavailable; install Go manually.' }
    & winget install --id GoLang.Go --exact
    if ($LASTEXITCODE -ne 0) { throw 'winget failed; install Go manually.' }
    Assert-GoVersion
} catch { Write-Error $_; exit 1 }
