param([switch]$Cli, [switch]$Help)
$ErrorActionPreference = 'Stop'
try {
    if ($Help) { Write-Output 'Usage: install.ps1 [-Cli] (default: desktop prerequisites)'; exit 0 }
    . (Join-Path $PSScriptRoot 'common.ps1')
    $null = Get-HostArch
    $minimum = if ($Cli) { 22 } else { 26 }
    Refresh-ToolPath
    if (-not (Test-GoVersion -MinimumMinor $minimum)) {
        if (-not (Get-Command winget -ErrorAction SilentlyContinue)) { throw 'winget is unavailable; install Go manually.' }
        & winget install --id GoLang.Go --exact
        if ($LASTEXITCODE -ne 0) { throw 'winget failed; install Go manually.' }
        Refresh-ToolPath
    }
    Assert-GoVersion -MinimumMinor $minimum
    Write-Output "Go 1.$minimum or newer is available."
    if (-not $Cli -and -not (Get-Command npm -ErrorAction SilentlyContinue)) {
        throw 'Go is available, but Node.js/npm is required for the desktop app. Install Node.js, then run build.ps1.'
    }
} catch { Write-Error $_; exit 1 }
