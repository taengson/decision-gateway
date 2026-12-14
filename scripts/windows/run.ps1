param(
    [Parameter(Position = 0)][string]$Config,
    [string]$Binary,
    [switch]$Check,
    [switch]$Cli,
    [switch]$Help
)
$ErrorActionPreference = 'Stop'
try {
    . (Join-Path $PSScriptRoot 'common.ps1')
    if ($Help) { Write-Output 'Usage: run.ps1 [-Cli [-Check] [-Binary PATH] [CONFIG]] (default: desktop app)'; exit 0 }
    $arch = Get-HostArch
    $root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
    if (-not $Cli) {
        if ($Check -or $PSBoundParameters.ContainsKey('Config') -or $PSBoundParameters.ContainsKey('Binary')) { throw 'Config, Binary and Check require -Cli.' }
        $desktop = Join-Path $root "dist/desktop/windows-$arch/decision-gateway-desktop.exe"
        if (-not (Test-Path -LiteralPath $desktop -PathType Leaf)) { throw "Desktop app not found. Build it with: $root/scripts/windows/build.ps1" }
        & $desktop
        exit $LASTEXITCODE
    }
    if (-not $PSBoundParameters.ContainsKey('Config')) {
        $Config = Join-Path $root 'examples/config.loopback.json'
        [Console]::Error.WriteLine("Using local demo configuration: $Config")
    }
    $explicitBinary = $PSBoundParameters.ContainsKey('Binary')
    if ($explicitBinary -and -not $Binary) { throw 'Binary path cannot be empty' }
    if (-not $Binary) {
        $Binary = Join-Path $root "dist/windows-$arch/decision-gateway.exe"
    }
    if (-not $Config -or -not (Test-Path -LiteralPath $Config -PathType Leaf)) { throw "Configuration file not found or not readable: $Config" }
    try { $file = [System.IO.File]::Open((Resolve-Path -LiteralPath $Config).Path, 'Open', 'Read', 'ReadWrite'); $file.Dispose() }
    catch { throw "Configuration file not readable: $Config" }
    if (-not (Test-Path -LiteralPath $Binary -PathType Leaf)) {
        if ($explicitBinary) { throw "Binary not found: $Binary" }
        throw "Binary not found: $Binary. Build it with: $root/scripts/windows/build.ps1 -Cli"
    }
    $Binary = (Resolve-Path -LiteralPath $Binary).Path
    if ($Check) { & $Binary -config $Config -check } else { & $Binary -config $Config }
    exit $LASTEXITCODE
} catch { Write-Error $_; exit 1 }
