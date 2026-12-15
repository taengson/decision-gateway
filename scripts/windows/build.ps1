param([switch]$Cli, [switch]$Help)
$ErrorActionPreference = 'Stop'
$tmp = $null
$desktopTmp = $null
$staging = $null
$backup = $null
try {
    if ($Help) { Write-Output 'Usage: build.ps1 [-Cli] (default: desktop app)'; exit 0 }
    . (Join-Path $PSScriptRoot 'common.ps1')
    $arch = Get-HostArch
    Refresh-ToolPath
    if ($Cli) { Assert-GoVersion } else { Assert-GoVersion -MinimumMinor 26 }
    $root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
    $out = if ($Cli) { Join-Path $root "dist/windows-$arch" } else { Join-Path $root "dist/desktop/windows-$arch" }
    $finalOut = $out
    if (-not $Cli) {
        $parent = Join-Path $root 'dist/desktop'
        New-Item -ItemType Directory -Force -Path $parent | Out-Null
        $staging = Join-Path $parent ('.desktop-build-' + [guid]::NewGuid().ToString('N'))
        $out = $staging
    }
    New-Item -ItemType Directory -Force -Path $out | Out-Null
    $tmp = Join-Path $out ('.decision-gateway-' + [guid]::NewGuid().ToString('N') + '.exe')
    $oldToolchain = $env:GOTOOLCHAIN; $oldCgo = $env:CGO_ENABLED; $oldOs = $env:GOOS; $oldArch = $env:GOARCH
    try {
        $env:GOTOOLCHAIN = 'local'; $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = $arch
        Push-Location $root
        try { & go build -o $tmp ./cmd/decision-gateway; if ($LASTEXITCODE -ne 0) { throw 'Build failed.' } } finally { Pop-Location }
        if (-not $Cli) {
            if (-not (Get-Command npm -ErrorAction SilentlyContinue)) { throw 'Node.js and npm are required for the desktop app.' }
            $desktopTmp = Join-Path $out ('.decision-gateway-desktop-' + [guid]::NewGuid().ToString('N') + '.exe')
            Push-Location (Join-Path $root 'desktop/app/frontend')
            try {
                & npm ci --no-audit --no-fund; if ($LASTEXITCODE -ne 0) { throw 'Frontend dependency installation failed.' }
                & npm run build; if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed.' }
            } finally { Pop-Location }
            Push-Location (Join-Path $root 'desktop/app')
            try { & go build -tags production -ldflags=-H=windowsgui -o $desktopTmp .; if ($LASTEXITCODE -ne 0) { throw 'Desktop build failed.' } } finally { Pop-Location }
        }
    } finally { $env:GOTOOLCHAIN = $oldToolchain; $env:CGO_ENABLED = $oldCgo; $env:GOOS = $oldOs; $env:GOARCH = $oldArch }
    $target = Join-Path $out 'decision-gateway.exe'
    Move-Item -Force -LiteralPath $tmp -Destination $target
    if (-not $Cli) { Move-Item -Force -LiteralPath $desktopTmp -Destination (Join-Path $out 'decision-gateway-desktop.exe') }
    if (-not $Cli) {
        $backupPath = Join-Path $parent ('.previous-' + $arch + '-' + [guid]::NewGuid().ToString('N'))
        $backup = Publish-DesktopBuild -Staging $staging -FinalOut $finalOut -Backup $backupPath
        $staging = $null
        if ($backup) { Write-Output "Previous build preserved: $backup" }
    }
    Write-Output (Join-Path $finalOut 'decision-gateway.exe')
} catch { Write-Error $_; exit 1 } finally {
    if ($tmp -and (Test-Path -LiteralPath $tmp)) { Remove-Item -LiteralPath $tmp -Force }
    if ($desktopTmp -and (Test-Path -LiteralPath $desktopTmp)) { Remove-Item -LiteralPath $desktopTmp -Force }
    if ($staging -and (Test-Path -LiteralPath $staging)) {
        foreach ($name in @('decision-gateway.exe', 'decision-gateway-desktop.exe')) {
            $file = Join-Path $staging $name
            if (Test-Path -LiteralPath $file -PathType Leaf) { Remove-Item -LiteralPath $file -Force }
        }
        Remove-Item -LiteralPath $staging -Force
    }
}
