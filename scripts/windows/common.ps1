function Get-HostArch {
    if ($env:OS -ne 'Windows_NT') { throw 'Windows is required.' }
    $arch = $env:PROCESSOR_ARCHITEW6432
    if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "Unsupported architecture: $arch" }
    }
}
function Test-GoVersion {
    param([int]$MinimumMinor = 22)
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { return $false }
    $old = $env:GOTOOLCHAIN
    try {
        $env:GOTOOLCHAIN = 'local'
        $version = & go version 2>$null
        if ($LASTEXITCODE -ne 0 -or "$version" -notmatch '^go version go(\d+)\.(\d+)') { return $false }
        return ([int]$Matches[1] -gt 1 -or ([int]$Matches[1] -eq 1 -and [int]$Matches[2] -ge $MinimumMinor))
    } finally { $env:GOTOOLCHAIN = $old }
}
function Assert-GoVersion {
    param([int]$MinimumMinor = 22)
    if (-not (Test-GoVersion -MinimumMinor $MinimumMinor)) { throw "Go 1.$MinimumMinor or newer required; install Go manually or update PATH and start a new shell." }
}

function Publish-DesktopBuild {
    param([string]$Staging, [string]$FinalOut, [string]$Backup)
    $movedOld = $false
    if (Test-Path -LiteralPath $FinalOut) {
        Move-Item -LiteralPath $FinalOut -Destination $Backup -ErrorAction Stop
        $movedOld = $true
    }
    try {
        Move-Item -LiteralPath $Staging -Destination $FinalOut -ErrorAction Stop
    } catch {
        $publishError = $_
        if ($movedOld -and -not (Test-Path -LiteralPath $FinalOut)) {
            try { Move-Item -LiteralPath $Backup -Destination $FinalOut -ErrorAction Stop }
            catch { throw "Build publish failed; previous build remains at $Backup. Restore it manually. $publishError" }
        }
        throw $publishError
    }
    if ($movedOld) { return $Backup }
}
